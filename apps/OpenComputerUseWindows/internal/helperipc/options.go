package helperipc

import (
	"encoding/json"
	"fmt"
	"math"
)

// Additive v0.2 cost-control bounds mirrored by the native helper and
// rtmedia. They describe capture.start/capture.configure options; legacy
// fields keep their existing helper ranges.
const (
	MinScalePercent  = 10
	MaxScalePercent  = 100
	ScalePercentStep = 5
	MinMaxFps        = 1
	MaxMaxFps        = 30
	MinBitrateKbps   = 4000
	MaxBitrateKbps   = 6000
	MinMaxLongEdge   = 2
	MaxMaxLongEdge   = 1920
	MinLegacyFps     = 1
	MaxLegacyFps     = 30

	// Additive image-tap capture.start bounds.
	MinImageTapQuality = 1
	MaxImageTapQuality = 100
	MinImageMaxBytes   = 16 * 1024
	MaxImageMaxBytes   = MaxImagePayloadBytes - ImageHeaderSize
)

// CodeProtocolInvalidParams is the helper/RPC error code used for invalid
// capture option values rejected client-side before sending a request.
const CodeProtocolInvalidParams = "protocol/invalid_params"

// CaptureConfigureOptions is the typed parameter set for capture.configure.
// Omitted (nil) fields preserve the live session value. ScalePercent changes
// while streaming are reported as requiresRestart by the helper so the
// runtime can stop/start capture honestly.
type CaptureConfigureOptions struct {
	ScalePercent    *int  `json:"scalePercent,omitempty"`
	MaxFps          *int  `json:"maxFps,omitempty"`
	BitrateKbps     *int  `json:"bitrateKbps,omitempty"`
	RequestKeyframe *bool `json:"requestKeyframe,omitempty"`
	BufferMinFps    *int  `json:"bufferMinFps,omitempty"`
}

func invalidCaptureParam(field, message string) *HelperError {
	return &HelperError{
		OcuCode:   CodeProtocolInvalidParams,
		Message:   message,
		Retryable: false,
		Details:   map[string]any{"field": field},
	}
}

// Validate checks ranges/step rules before any request is sent to the helper.
func (o CaptureConfigureOptions) Validate() error {
	if o.ScalePercent != nil && !validScalePercent(*o.ScalePercent) {
		return invalidCaptureParam("scalePercent", "scalePercent must be an integer 10..100 on the 5-percent step grid")
	}
	if o.MaxFps != nil && (*o.MaxFps < MinMaxFps || *o.MaxFps > MaxMaxFps) {
		return invalidCaptureParam("maxFps", "maxFps must be an integer 1..30")
	}
	if o.BitrateKbps != nil && (*o.BitrateKbps < MinBitrateKbps || *o.BitrateKbps > MaxBitrateKbps) {
		return invalidCaptureParam("bitrateKbps", "bitrateKbps must be an integer 4000..6000")
	}
	if o.BufferMinFps != nil && (*o.BufferMinFps < MinMaxFps || *o.BufferMinFps > MaxMaxFps) {
		return invalidCaptureParam("bufferMinFps", "bufferMinFps must be an integer 1..30")
	}
	return nil
}

// Params returns the JSON-RPC params object containing only provided fields.
func (o CaptureConfigureOptions) Params() map[string]any {
	params := map[string]any{}
	if o.ScalePercent != nil {
		params["scalePercent"] = *o.ScalePercent
	}
	if o.MaxFps != nil {
		params["maxFps"] = *o.MaxFps
	}
	if o.BitrateKbps != nil {
		params["bitrateKbps"] = *o.BitrateKbps
	}
	if o.RequestKeyframe != nil {
		params["requestKeyframe"] = *o.RequestKeyframe
	}
	if o.BufferMinFps != nil {
		params["bufferMinFps"] = *o.BufferMinFps
	}
	return params
}

func validScalePercent(pct int) bool {
	return pct >= MinScalePercent && pct <= MaxScalePercent && (pct-MinScalePercent)%ScalePercentStep == 0
}

func optionInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint:
		if uint64(n) > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case uint64:
		if n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case float32:
		f := float64(n)
		if math.Trunc(f) != f || math.IsInf(f, 0) || math.IsNaN(f) || f > math.MaxInt || f < math.MinInt {
			return 0, false
		}
		return int(f), true
	case float64:
		if math.Trunc(n) != n || math.IsInf(n, 0) || math.IsNaN(n) || n > math.MaxInt || n < math.MinInt {
			return 0, false
		}
		return int(n), true
	case json.Number:
		parsed, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(parsed), true
	default:
		return 0, false
	}
}

// ValidateCaptureStartOptions validates capture.start options, covering both
// legacy fields (fps, bitrateKbps, maxLongEdge) and additive v0.2 fields
// (scalePercent, maxFps). Unknown fields are rejected to match the helper's
// closed-schema parser.
func ValidateCaptureStartOptions(options map[string]any) error {
	maxFps := MaxMaxFps
	if raw, ok := options["maxFps"]; ok {
		n, okInt := optionInt(raw)
		if !okInt || n < MinMaxFps || n > MaxMaxFps {
			return invalidCaptureParam("options.maxFps", "options.maxFps must be an integer 1..30")
		}
		maxFps = n
	}
	for key, raw := range options {
		switch key {
		case "fps":
			n, ok := optionInt(raw)
			if !ok || n < MinLegacyFps || n > MaxLegacyFps {
				return invalidCaptureParam("options.fps", "options.fps must be an integer 1..30")
			}
		case "bitrateKbps":
			n, ok := optionInt(raw)
			if !ok || n < MinBitrateKbps || n > MaxBitrateKbps {
				return invalidCaptureParam("options.bitrateKbps", "options.bitrateKbps must be an integer 4000..6000")
			}
		case "maxLongEdge":
			n, ok := optionInt(raw)
			if !ok || n < MinMaxLongEdge || n > MaxMaxLongEdge {
				return invalidCaptureParam("options.maxLongEdge", "options.maxLongEdge must be an integer 2..1920")
			}
		case "scalePercent":
			n, ok := optionInt(raw)
			if !ok || !validScalePercent(n) {
				return invalidCaptureParam("options.scalePercent", "options.scalePercent must be an integer 10..100 on the 5-percent step grid")
			}
		case "maxFps":
			// Validated above before the closed-schema loop so bufferMinFps can
			// be checked against it independent of map iteration order.
		case "imageTap":
			if _, ok := raw.(bool); !ok {
				return invalidCaptureParam("options.imageTap", "options.imageTap must be a boolean")
			}
		case "bufferMinFps":
			n, ok := optionInt(raw)
			if !ok || n < MinMaxFps || n > MaxMaxFps {
				return invalidCaptureParam("options.bufferMinFps", "options.bufferMinFps must be an integer 1..30")
			}
			if n > maxFps {
				return invalidCaptureParam("options.bufferMinFps", "options.bufferMinFps must not exceed maxFps")
			}
		case "imageTapQuality":
			n, ok := optionInt(raw)
			if !ok || n < MinImageTapQuality || n > MaxImageTapQuality {
				return invalidCaptureParam("options.imageTapQuality", "options.imageTapQuality must be an integer 1..100")
			}
		case "imageTapMaxBytes":
			n, ok := optionInt(raw)
			if !ok || n < MinImageMaxBytes || n > MaxImageMaxBytes {
				return invalidCaptureParam("options.imageTapMaxBytes", "options.imageTapMaxBytes is outside the supported range")
			}
		default:
			return invalidCaptureParam("options."+key, fmt.Sprintf("unknown capture.start option: %s", key))
		}
	}
	return nil
}
