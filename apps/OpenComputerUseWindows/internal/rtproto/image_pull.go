package rtproto

import (
	"encoding/json"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

// ImagePullParams is the closed-schema image pull request parameter object.
//
// Kind selects latest, lastN or since. Count is required for lastN (number of
// frames) and for since (maximum number of frames, mapped to
// rtmedia.PullRequest.Max). SinceFrameID is only valid for since. MaxBytes
// optionally caps total encoded payload bytes.
type ImagePullParams struct {
	Kind         string `json:"kind"`
	Count        int    `json:"count,omitempty"`
	SinceFrameID uint64 `json:"sinceFrameId,omitempty"`
	MaxBytes     int    `json:"maxBytes,omitempty"`
}

// DecodeImagePullParams strictly decodes and validates an image pull parameter
// object. Unknown fields, duplicate fields, trailing JSON values, non-object
// values and non-integer numbers are rejected. Kind-specific rules and range
// validation are delegated to the rtmedia.PullRequest mapping.
func DecodeImagePullParams(data []byte) (ImagePullParams, error) {
	var p ImagePullParams
	fields := map[string]func(json.RawMessage) error{
		"kind": func(raw json.RawMessage) error {
			v, err := parseStringField(raw, "kind")
			if err != nil {
				return err
			}
			p.Kind = v
			return nil
		},
		"count": func(raw json.RawMessage) error {
			v, err := parseIntField(raw, "count")
			if err != nil {
				return err
			}
			p.Count = v
			return nil
		},
		"sinceFrameId": func(raw json.RawMessage) error {
			v, err := parseUint64Field(raw, "sinceFrameId")
			if err != nil {
				return err
			}
			p.SinceFrameID = v
			return nil
		},
		"maxBytes": func(raw json.RawMessage) error {
			v, err := parseIntField(raw, "maxBytes")
			if err != nil {
				return err
			}
			p.MaxBytes = v
			return nil
		},
	}
	if err := decodeClosedObject(data, "", fields); err != nil {
		return ImagePullParams{}, err
	}
	if _, err := p.ToPullRequest(); err != nil {
		return ImagePullParams{}, err
	}
	return p, nil
}

// Validate checks the image pull parameter object by mapping it to a
// rtmedia.PullRequest and validating that request.
func (p ImagePullParams) Validate() error {
	_, err := p.ToPullRequest()
	return err
}

// ToPullRequest maps ImagePullParams onto the rtmedia pull contract and
// validates the resulting request. For since requests, Count is mapped to
// rtmedia.PullRequest.Max because rtmedia caps since results with Max.
func (p ImagePullParams) ToPullRequest() (rtmedia.PullRequest, error) {
	var req rtmedia.PullRequest
	switch rtmedia.PullKind(p.Kind) {
	case rtmedia.PullKindLatest:
		req = rtmedia.PullRequest{
			Kind:         rtmedia.PullKindLatest,
			Count:        p.Count,
			SinceFrameID: p.SinceFrameID,
			MaxBytes:     p.MaxBytes,
		}
	case rtmedia.PullKindLastN:
		req = rtmedia.PullRequest{
			Kind:         rtmedia.PullKindLastN,
			Count:        p.Count,
			SinceFrameID: p.SinceFrameID,
			MaxBytes:     p.MaxBytes,
		}
	case rtmedia.PullKindSince:
		req = rtmedia.PullRequest{
			Kind:         rtmedia.PullKindSince,
			SinceFrameID: p.SinceFrameID,
			Max:          p.Count,
			MaxBytes:     p.MaxBytes,
		}
	default:
		req = rtmedia.PullRequest{
			Kind:     rtmedia.PullKind(p.Kind),
			MaxBytes: p.MaxBytes,
		}
	}
	if err := req.Validate(); err != nil {
		return rtmedia.PullRequest{}, err
	}
	return req, nil
}
