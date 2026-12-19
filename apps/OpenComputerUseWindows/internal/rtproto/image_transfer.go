package rtproto

import (
	"encoding/json"
	"fmt"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

// MinImageChunkBytes is the smallest accepted chunk budget for
// PlanImageTransfer. Non-positive chunk budgets are rejected.
const MinImageChunkBytes = 1

// ImageResourceChunkBytes is the runtime's bounded raw chunk size for the
// additive images.chunk resource transport. Base64 expansion stays well under
// the 64KiB v0.2 control-message budget.
const ImageResourceChunkBytes = 16 << 10

const (
	maxImageResourceIDBytes = 64
	maxImageChunkIndex      = 1 << 20
)

// ImageChunkParams is the closed-schema parameter object for images.chunk.
// ResourceID identifies the session-local transfer created by images.pull;
// TransferID and ChunkIndex select one bounded chunk from its manifest.
type ImageChunkParams struct {
	ResourceID string `json:"resourceId"`
	TransferID string `json:"transferId"`
	ChunkIndex int    `json:"chunkIndex"`
}

func validImageResourceToken(s string) bool {
	if len(s) == 0 || len(s) > maxImageResourceIDBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// DecodeImageChunkParams strictly decodes and validates an images.chunk
// parameter object. Unknown/duplicate fields and trailing JSON are rejected.
func DecodeImageChunkParams(data []byte) (ImageChunkParams, error) {
	p := ImageChunkParams{ChunkIndex: -1}
	fields := map[string]func(json.RawMessage) error{
		"resourceId": func(raw json.RawMessage) error {
			v, err := parseStringField(raw, "resourceId")
			if err != nil {
				return err
			}
			p.ResourceID = v
			return nil
		},
		"transferId": func(raw json.RawMessage) error {
			v, err := parseStringField(raw, "transferId")
			if err != nil {
				return err
			}
			p.TransferID = v
			return nil
		},
		"chunkIndex": func(raw json.RawMessage) error {
			v, err := parseIntField(raw, "chunkIndex")
			if err != nil {
				return err
			}
			p.ChunkIndex = v
			return nil
		},
	}
	if err := decodeClosedObject(data, "", fields); err != nil {
		return ImageChunkParams{}, err
	}
	if !validImageResourceToken(p.ResourceID) {
		return ImageChunkParams{}, newError(CodeInvalidParams, "resourceId", "resourceId is invalid", nil)
	}
	if !validImageResourceToken(p.TransferID) {
		return ImageChunkParams{}, newError(CodeInvalidParams, "transferId", "transferId is invalid", nil)
	}
	if p.ChunkIndex < 0 || p.ChunkIndex > maxImageChunkIndex {
		return ImageChunkParams{}, newError(CodeInvalidParams, "chunkIndex", "chunkIndex must be within [0,1048576]", nil)
	}
	return p, nil
}

// ImageManifestEntry describes one encoded frame in a chunked resource
// transfer. Frame metadata is embedded and contains only JSON-safe fields;
// image bytes are never part of the manifest. TransferID is deterministic and
// sequential within a plan ("img_0", "img_1", ... in input order).
type ImageManifestEntry struct {
	TransferID string `json:"transferId"`
	rtmedia.FrameMeta
	ChunkCount int `json:"chunkCount"`
	TotalBytes int `json:"totalBytes"`
}

// ImageChunk is one bounded slice of encoded image bytes belonging to a
// manifest entry. Bytes holds raw payload only and is excluded from JSON so
// control-plane metadata never carries image bytes or base64.
type ImageChunk struct {
	TransferID string `json:"transferId"`
	FrameID    uint64 `json:"frameId"`
	ChunkIndex int    `json:"chunkIndex"`
	Offset     int    `json:"offset"`
	TotalBytes int    `json:"totalBytes"`
	Bytes      []byte `json:"-"`
}

// ImageTransfer is a deterministic chunked transfer plan for a set of encoded
// frames. Manifest is JSON-safe metadata; Chunks carries raw bytes in memory
// with each chunk bounded by the requested maxChunkBytes.
type ImageTransfer struct {
	Manifest   []ImageManifestEntry `json:"manifest"`
	Chunks     []ImageChunk         `json:"chunks"`
	TotalBytes int                  `json:"totalBytes"`
}

// PlanImageTransfer builds a deterministic chunked resource transfer plan for
// frames. Transfer IDs are sequential ("img_0", "img_1", ...) in input order.
// Every frame is validated with rtmedia.EncodedImage.Validate; every chunk is
// a copied slice of at most maxChunkBytes bytes, ordered by frame and chunk
// index with contiguous offsets. maxChunkBytes must be >= MinImageChunkBytes.
//
// Chunk payload bytes are held in ImageChunk.Bytes with json:"-" so marshaling
// an ImageTransfer emits metadata only.
func PlanImageTransfer(frames []rtmedia.EncodedImage, maxChunkBytes int) (ImageTransfer, error) {
	if maxChunkBytes < MinImageChunkBytes {
		return ImageTransfer{}, newError(
			CodeInvalidTransferPlan,
			"maxChunkBytes",
			fmt.Sprintf("maxChunkBytes must be >= %d, got %d", MinImageChunkBytes, maxChunkBytes),
			map[string]any{"requested": maxChunkBytes, "min": MinImageChunkBytes},
		)
	}

	transfer := ImageTransfer{
		Manifest: make([]ImageManifestEntry, 0, len(frames)),
		Chunks:   make([]ImageChunk, 0),
	}
	for frameIndex, frame := range frames {
		if err := frame.Validate(); err != nil {
			return ImageTransfer{}, fmt.Errorf("rtproto: frame %d: %w", frameIndex, err)
		}
		transferID := fmt.Sprintf("img_%d", frameIndex)
		data := frame.Data
		total := len(data)
		chunkCount := (total + maxChunkBytes - 1) / maxChunkBytes
		transfer.Manifest = append(transfer.Manifest, ImageManifestEntry{
			TransferID: transferID,
			FrameMeta:  frame.FrameMeta,
			ChunkCount: chunkCount,
			TotalBytes: total,
		})
		for chunkIndex, offset := 0, 0; offset < total; chunkIndex, offset = chunkIndex+1, offset+maxChunkBytes {
			end := offset + maxChunkBytes
			if end > total {
				end = total
			}
			payload := make([]byte, end-offset)
			copy(payload, data[offset:end])
			transfer.Chunks = append(transfer.Chunks, ImageChunk{
				TransferID: transferID,
				FrameID:    frame.FrameID,
				ChunkIndex: chunkIndex,
				Offset:     offset,
				TotalBytes: total,
				Bytes:      payload,
			})
		}
		transfer.TotalBytes += total
	}
	return transfer, nil
}
