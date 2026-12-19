package runtimecmd

import (
	"encoding/json"
	"runtime"
)

const (
	// ProtocolVersion is the frozen pipe protocol version from
	// docs/design-docs/skydive-realtime/13-protocol-v0.1.md.
	ProtocolVersion = "0.1"
	// Profile is the realtime profile identifier from the same specification.
	Profile = "io.opencomputeruse/realtime/v1"
	// MaxControlMessageBytes is the v0.1 control frame budget (including line
	// terminator) until a WebRTC adapter negotiates a smaller SDP value.
	MaxControlMessageBytes = 65536
)

// Capability mirrors the v0.1 status object. Every capability this skeleton
// does not implement must report unavailable with a machine-readable reason.
type Capability struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// Limitation mirrors capabilities.limitations[] from the v0.1 specification.
type Limitation struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type VideoCapabilities struct {
	PrimaryMonitor Capability `json:"primaryMonitor"`
	Window         Capability `json:"window"`
	Desktop        Capability `json:"desktop"`
	Audio          Capability `json:"audio"`
}

type MediaCapabilities struct {
	Video VideoCapabilities `json:"video"`
}

type WaitCapabilities struct {
	Duration   bool `json:"duration"`
	Conditions bool `json:"conditions"`
}

type ActionsCapabilities struct {
	Stream         Capability       `json:"stream"`
	SupportedTypes []string         `json:"supportedTypes"`
	Wait           WaitCapabilities `json:"wait"`
	GlobalInput    Capability       `json:"globalInput"`
}

type HostDialogCapabilities struct {
	HostDialog Capability `json:"hostDialog"`
}

type SafetyCapabilities struct {
	Confirmation     HostDialogCapabilities `json:"confirmation"`
	CaptureConsent   HostDialogCapabilities `json:"captureConsent"`
	ProtectedTargets Capability             `json:"protectedTargets"`
	WindowsHello     Capability             `json:"windowsHello"`
	PolicyHook       Capability             `json:"policyHook"`
}

type TransportCapabilities struct {
	Control   Capability `json:"control"`
	Events    Capability `json:"events"`
	Blob      Capability `json:"blob"`
	Reconnect Capability `json:"reconnect"`
}

type Capabilities struct {
	SpecVersion            string                `json:"specVersion"`
	MaxControlMessageBytes int                   `json:"maxControlMessageBytes"`
	Media                  MediaCapabilities     `json:"media"`
	Observe                Capability            `json:"observe"`
	Actions                ActionsCapabilities   `json:"actions"`
	Safety                 SafetyCapabilities    `json:"safety"`
	Transport              TransportCapabilities `json:"transport"`
	Overlay                Capability            `json:"overlay"`
	Takeover               Capability            `json:"takeover"`
	ToolsOverRealtime      Capability            `json:"toolsOverRealtime"`
	Limitations            []Limitation          `json:"limitations"`
}

// Endpoint is the on-disk discovery document at
// %LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json. It is owner-only and
// the token must never appear in logs, status output, or renderer data.
type Endpoint struct {
	PipeName        string `json:"pipeName"`
	ProtocolVersion string `json:"protocolVersion"`
	Token           string `json:"token"`
	RuntimePID      int    `json:"runtimePid"`
}

// Status is the truthful, read-only runtime status. It never contains the
// pipe token, endpoint path, media payloads, action text, or snapshots.
type Status struct {
	RuntimePID         int          `json:"runtimePid"`
	Version            string       `json:"version"`
	ProtocolVersion    string       `json:"protocolVersion"`
	Profile            string       `json:"profile"`
	Platform           string       `json:"platform"`
	PlatformSupported  bool         `json:"platformSupported"`
	Running            bool         `json:"running"`
	State              string       `json:"state"`
	Reason             string       `json:"reason,omitempty"`
	Listening          bool         `json:"listening"`
	EndpointPresent    bool         `json:"endpointPresent"`
	NamedPipe          Capability   `json:"namedPipe"`
	Helper             Capability   `json:"helper"`
	Media              Capability   `json:"media"`
	WebRTC             Capability   `json:"webrtc"`
	Network            Capability   `json:"network"`
	ActiveConnectionID *string      `json:"activeConnectionId"`
	Session            any          `json:"session"`
	Capabilities       Capabilities `json:"capabilities"`
}

func unavailable(reason string) Capability {
	return Capability{Status: "unavailable", Reason: reason}
}

func unavailableCapabilities() Capabilities {
	raw, err := json.Marshal(probeCapabilities())
	if err == nil {
		var caps Capabilities
		if unmarshalErr := json.Unmarshal(raw, &caps); unmarshalErr == nil {
			return caps
		}
	}
	return Capabilities{SpecVersion: ProtocolVersion, MaxControlMessageBytes: MaxControlMessageBytes}
}

// PublicCapabilities returns a copy of the realtime capability object derived
// from runtime facts for CLI output. It never starts capture.
func PublicCapabilities() map[string]any {
	return probeCapabilities()
}

func baseStatus(version string) Status {
	platform := runtime.GOOS
	helperCap := Capability{Status: "available"}
	mediaCap := Capability{Status: "unavailable", Reason: "helper_not_started"}
	if !helperExecutablePresent() {
		helperCap = unavailable("helper_missing")
		mediaCap = unavailable("helper_missing")
	}
	if platform != "windows" {
		helperCap = unavailable("platform_not_supported")
		mediaCap = unavailable("platform_not_supported")
	}
	return Status{
		RuntimePID:         0,
		Version:            version,
		ProtocolVersion:    ProtocolVersion,
		Profile:            Profile,
		Platform:           platform,
		PlatformSupported:  platform == "windows",
		Running:            false,
		State:              "stopped",
		Reason:             "runtime_not_running",
		Listening:          false,
		EndpointPresent:    false,
		NamedPipe:          unavailable("runtime_not_running"),
		Helper:             helperCap,
		Media:              mediaCap,
		WebRTC:             Capability{Status: "degraded", Reason: "signaling_only_loopback_provisional_not_s1"},
		Network:            unavailable("local_named_pipe_only"),
		ActiveConnectionID: nil,
		Session:            nil,
		Capabilities:       unavailableCapabilities(),
	}
}
