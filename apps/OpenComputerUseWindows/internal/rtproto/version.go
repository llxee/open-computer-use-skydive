package rtproto

import "github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"

// Protocol version and profile constants.
const (
	// SpecVersionV1 is the frozen v0.1 specification version. It remains
	// negotiated and preserved as-is.
	SpecVersionV1 = "0.1"
	// SpecVersionV2 is the additive v0.2 contract version scaffolded here.
	SpecVersionV2 = "0.2"
	// Profile is the realtime profile identifier shared by v0.1 and additive
	// v0.2 capabilities.
	Profile = "io.opencomputeruse/realtime/v1"

	// MaxControlMessageBytes is the v0.2 control-message byte budget declared
	// in the additive capability document.
	MaxControlMessageBytes = 65536

	// MaxObservationTextBytes bounds the additive v0.2 observe text rendering
	// of visible control names and non-password values.
	MaxObservationTextBytes = 12288
)

// NegotiateVersion selects an exact supported specification version. Only
// "0.1" and "0.2" are accepted; empty, whitespace-padded, partial or unknown
// versions are rejected without fallback guessing. v0.1 is preserved as-is.
func NegotiateVersion(requested string) (negotiated string, ok bool) {
	switch requested {
	case SpecVersionV1:
		return SpecVersionV1, true
	case SpecVersionV2:
		return SpecVersionV2, true
	default:
		return "", false
	}
}

// ExtensionCapabilities returns a fresh, deterministic, JSON-serializable
// additive v0.2 capability document. It contains primitive values only and
// never exposes shared mutable state between calls.
//
// The document is contract scaffolding: limitations explicitly record remaining gaps
// in native helper Image Tap capture, helper media reconfiguration, and chunked resources.
func ExtensionCapabilities() map[string]any {
	return map[string]any{
		"specVersion":            SpecVersionV2,
		"maxControlMessageBytes": MaxControlMessageBytes,
		"media": map[string]any{
			"config": mediaConfigCapabilities(),
			"images": map[string]any{
				"pull": imagePullCapabilities(),
			},
		},
		"observation": map[string]any{
			"text":                   true,
			"maxTextBytes":           MaxObservationTextBytes,
			"passwordValuesWithheld": true,
			"compactElements":        true,
			"compactElementActions":  true,
		},
		"limitations": []map[string]any{
			{
				"code":     "image_tap_not_wired",
				"severity": "unavailable",
				"message":  "Native helper Image Tap capture is not wired; images.pull serves the in-memory runtime buffer only.",
			},
			{
				"code":     "media_configure_not_applied_to_helper",
				"severity": "degraded",
				"message":  "Runtime logical media configuration applies, but the native helper capture pipeline is not reconfigured.",
			},
			{
				"code":     "chunked_resource_not_wired",
				"severity": "unavailable",
				"message":  "images.pull returns metadata/manifest only; dedicated chunked resource transport is not wired.",
			},
		},
	}
}

func mediaConfigCapabilities() map[string]any {
	return map[string]any{
		"scalePercent": map[string]any{
			"min":     rtmedia.MinScalePercent,
			"max":     rtmedia.MaxScalePercent,
			"step":    rtmedia.ScalePercentStep,
			"default": rtmedia.DefaultScalePercent,
		},
		"maxFps": map[string]any{
			"min":     rtmedia.MinFPS,
			"max":     rtmedia.MaxFPS,
			"default": rtmedia.DefaultMaxFPS,
		},
		"buffer": map[string]any{
			"bufferMinFps": map[string]any{
				"min":     rtmedia.MinFPS,
				"max":     rtmedia.MaxFPS,
				"default": rtmedia.DefaultBufferMinFps,
			},
			"maxBufferImages": map[string]any{
				"min":     1,
				"default": rtmedia.DefaultMaxBufferImages,
			},
			"maxBufferBytes": map[string]any{
				"min":     1,
				"default": rtmedia.DefaultMaxBufferBytes,
			},
			"maxFrameAgeMs": map[string]any{
				"min":     0,
				"default": rtmedia.DefaultMaxFrameAgeMs,
			},
		},
	}
}

func imagePullCapabilities() map[string]any {
	return map[string]any{
		"kinds": []string{
			string(rtmedia.PullKindLatest),
			string(rtmedia.PullKindLastN),
			string(rtmedia.PullKindSince),
		},
		"formats": []string{
			string(rtmedia.FormatJPEG),
			string(rtmedia.FormatPNG),
		},
		"transport":  "chunked_resource",
		"memoryOnly": true,
	}
}
