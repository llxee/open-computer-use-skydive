package rtproto

import (
	"encoding/json"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

// MediaConfigureBufferParams is the closed-schema buffer subset accepted by
// media.configure. Pointer fields distinguish omitted values from explicit
// zero values, enabling partial updates.
type MediaConfigureBufferParams struct {
	BufferMinFps    *int `json:"bufferMinFps,omitempty"`
	MaxBufferImages *int `json:"maxBufferImages,omitempty"`
	MaxBufferBytes  *int `json:"maxBufferBytes,omitempty"`
	MaxFrameAgeMs   *int `json:"maxFrameAgeMs,omitempty"`
	HistoryWindowMs *int `json:"historyWindowMs,omitempty"`
}

// MediaConfigureParams is the closed-schema media.configure request parameter
// object. All fields are optional; omitted fields preserve the base
// rtmedia.Config on Apply.
type MediaConfigureParams struct {
	ScalePercent *int                        `json:"scalePercent,omitempty"`
	MaxFps       *int                        `json:"maxFps,omitempty"`
	Buffer       *MediaConfigureBufferParams `json:"buffer,omitempty"`
}

// DecodeMediaConfigureParams strictly decodes a media.configure parameter
// object. Unknown fields (including nested buffer fields), duplicate fields,
// trailing JSON values, non-object values and non-integer numbers are rejected
// with CodeInvalidParams errors. Range/conflict validation happens in Apply.
func DecodeMediaConfigureParams(data []byte) (MediaConfigureParams, error) {
	var p MediaConfigureParams
	fields := map[string]func(json.RawMessage) error{
		"scalePercent": func(raw json.RawMessage) error {
			v, err := parseIntField(raw, "scalePercent")
			if err != nil {
				return err
			}
			p.ScalePercent = &v
			return nil
		},
		"maxFps": func(raw json.RawMessage) error {
			v, err := parseIntField(raw, "maxFps")
			if err != nil {
				return err
			}
			p.MaxFps = &v
			return nil
		},
		"buffer": func(raw json.RawMessage) error {
			b, err := decodeMediaConfigureBufferParams(raw)
			if err != nil {
				return err
			}
			p.Buffer = &b
			return nil
		},
	}
	if err := decodeClosedObject(data, "", fields); err != nil {
		return MediaConfigureParams{}, err
	}
	return p, nil
}

func decodeMediaConfigureBufferParams(raw json.RawMessage) (MediaConfigureBufferParams, error) {
	var b MediaConfigureBufferParams
	fields := map[string]func(json.RawMessage) error{
		"bufferMinFps": func(v json.RawMessage) error {
			n, err := parseIntField(v, "buffer.bufferMinFps")
			if err != nil {
				return err
			}
			b.BufferMinFps = &n
			return nil
		},
		"maxBufferImages": func(v json.RawMessage) error {
			n, err := parseIntField(v, "buffer.maxBufferImages")
			if err != nil {
				return err
			}
			b.MaxBufferImages = &n
			return nil
		},
		"maxBufferBytes": func(v json.RawMessage) error {
			n, err := parseIntField(v, "buffer.maxBufferBytes")
			if err != nil {
				return err
			}
			b.MaxBufferBytes = &n
			return nil
		},
		"maxFrameAgeMs": func(v json.RawMessage) error {
			n, err := parseIntField(v, "buffer.maxFrameAgeMs")
			if err != nil {
				return err
			}
			b.MaxFrameAgeMs = &n
			return nil
		},
		"historyWindowMs": func(v json.RawMessage) error {
			n, err := parseIntField(v, "buffer.historyWindowMs")
			if err != nil {
				return err
			}
			b.HistoryWindowMs = &n
			return nil
		},
	}
	if err := decodeClosedObject(raw, "buffer.", fields); err != nil {
		return MediaConfigureBufferParams{}, err
	}
	return b, nil
}

// Apply partially updates base with the non-nil fields in p and validates the
// resulting configuration via rtmedia.Config.Validate. Conflicting values such
// as bufferMinFps > maxFps are rejected with rtmedia's structured
// CodeConfigConflict error (no silent clamping).
func (p MediaConfigureParams) Apply(base rtmedia.Config) (rtmedia.Config, error) {
	cfg := base
	if p.ScalePercent != nil {
		cfg.ScalePercent = *p.ScalePercent
	}
	if p.MaxFps != nil {
		cfg.MaxFps = *p.MaxFps
	}
	if p.Buffer != nil {
		if p.Buffer.BufferMinFps != nil {
			cfg.Buffer.BufferMinFps = *p.Buffer.BufferMinFps
		}
		if p.Buffer.MaxBufferImages != nil {
			cfg.Buffer.MaxBufferImages = *p.Buffer.MaxBufferImages
		}
		if p.Buffer.MaxBufferBytes != nil {
			cfg.Buffer.MaxBufferBytes = *p.Buffer.MaxBufferBytes
		}
		if p.Buffer.MaxFrameAgeMs != nil {
			cfg.Buffer.MaxFrameAgeMs = *p.Buffer.MaxFrameAgeMs
		}
		if p.Buffer.HistoryWindowMs != nil {
			cfg.Buffer.HistoryWindowMs = *p.Buffer.HistoryWindowMs
		}
	}
	if err := cfg.Validate(); err != nil {
		return rtmedia.Config{}, err
	}
	return cfg, nil
}

// Effective applies p to base and returns a deterministic JSON-serializable
// map documenting explicitly requested values, the effective configuration
// after validation, and the rtmedia defaults. The map contains only primitive
// JSON values (no image bytes or shared mutable state).
func (p MediaConfigureParams) Effective(base rtmedia.Config) (map[string]any, error) {
	cfg, err := p.Apply(base)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"requested": p.requestedMap(),
		"effective": mediaConfigMap(cfg),
		"defaults":  mediaConfigMap(rtmedia.DefaultConfig()),
	}, nil
}

func (p MediaConfigureParams) requestedMap() map[string]any {
	out := map[string]any{}
	if p.ScalePercent != nil {
		out["scalePercent"] = *p.ScalePercent
	}
	if p.MaxFps != nil {
		out["maxFps"] = *p.MaxFps
	}
	if p.Buffer != nil {
		buf := map[string]any{}
		if p.Buffer.BufferMinFps != nil {
			buf["bufferMinFps"] = *p.Buffer.BufferMinFps
		}
		if p.Buffer.MaxBufferImages != nil {
			buf["maxBufferImages"] = *p.Buffer.MaxBufferImages
		}
		if p.Buffer.MaxBufferBytes != nil {
			buf["maxBufferBytes"] = *p.Buffer.MaxBufferBytes
		}
		if p.Buffer.MaxFrameAgeMs != nil {
			buf["maxFrameAgeMs"] = *p.Buffer.MaxFrameAgeMs
		}
		if p.Buffer.HistoryWindowMs != nil {
			buf["historyWindowMs"] = *p.Buffer.HistoryWindowMs
		}
		out["buffer"] = buf
	}
	return out
}

func mediaConfigMap(cfg rtmedia.Config) map[string]any {
	return map[string]any{
		"scalePercent": cfg.ScalePercent,
		"maxFps":       cfg.MaxFps,
		"buffer": map[string]any{
			"bufferMinFps":    cfg.Buffer.BufferMinFps,
			"maxBufferImages": cfg.Buffer.MaxBufferImages,
			"maxBufferBytes":  cfg.Buffer.MaxBufferBytes,
			"maxFrameAgeMs":   cfg.Buffer.MaxFrameAgeMs,
			"historyWindowMs": cfg.Buffer.HistoryWindowMs,
		},
	}
}
