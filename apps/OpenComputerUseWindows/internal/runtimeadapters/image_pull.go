package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

// imageFrameJSON is one direct image frame in an images.pull response or an
// optional inline image in an observe response. Data and DataBase64 are
// aliases; exactly one may be present. Both are JSON strings containing
// base64-encoded encoded-image bytes.
type imageFrameJSON struct {
	FrameID          uint64 `json:"frameId"`
	PtsUs            int64  `json:"ptsUs"`
	CapturedAtUs     int64  `json:"capturedAtUs,omitempty"`
	GeometryRevision uint64 `json:"geometryRevision"`
	SourceWidth      int    `json:"sourceWidth"`
	SourceHeight     int    `json:"sourceHeight"`
	ImageWidth       int    `json:"imageWidth"`
	ImageHeight      int    `json:"imageHeight"`
	ScalePercent     int    `json:"scalePercent"`
	Format           string `json:"format"`
	ByteSize         int    `json:"byteSize"`
	Key              bool   `json:"key,omitempty"`
	Quality          int    `json:"quality,omitempty"`
	Data             string `json:"data,omitempty"`
	DataBase64       string `json:"dataBase64,omitempty"`
}

// imageChunkJSON is one chunk in a manifest transfer. Metadata mirrors
// rtproto.ImageChunk; Bytes is carried as base64 in data/dataBase64 because
// control-plane metadata never embeds raw bytes.
type imageChunkJSON struct {
	TransferID string `json:"transferId"`
	FrameID    uint64 `json:"frameId"`
	ChunkIndex int    `json:"chunkIndex"`
	Offset     int    `json:"offset"`
	TotalBytes int    `json:"totalBytes"`
	Data       string `json:"data,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`
}

type imageResourceJSON struct {
	ResourceID     string `json:"resourceId"`
	Transport      string `json:"transport,omitempty"`
	ChunkSizeBytes int    `json:"chunkSizeBytes,omitempty"`
	ChunkCount     int    `json:"chunkCount"`
	TotalBytes     int64  `json:"totalBytes"`
	ExpiresAt      string `json:"expiresAt,omitempty"`
}

type imageChunkResponse struct {
	State      string          `json:"state"`
	ResourceID string          `json:"resourceId,omitempty"`
	Chunk      *imageChunkJSON `json:"chunk"`
}

const (
	maxImageResourceIDBytes = 64
	maxImageResourceChunks  = 4096
)

type imagePullResponse struct {
	InputGuard         json.RawMessage               `json:"inputGuard"`
	Frames             *[]imageFrameJSON             `json:"frames,omitempty"`
	Manifest           *[]rtproto.ImageManifestEntry `json:"manifest,omitempty"`
	Chunks             *[]imageChunkJSON             `json:"chunks,omitempty"`
	Resource           *imageResourceJSON            `json:"resource,omitempty"`
	Truncated          bool                          `json:"truncated,omitempty"`
	RequestedWindowMs  int                           `json:"requestedWindowMs,omitempty"`
	EndMs              int                           `json:"endMs,omitempty"`
	AvailableWindowMs  int64                         `json:"availableWindowMs,omitempty"`
	OldestCapturedAtUs int64                         `json:"oldestCapturedAtUs,omitempty"`
	NewestCapturedAtUs int64                         `json:"newestCapturedAtUs,omitempty"`
	Degraded           bool                          `json:"degraded,omitempty"`
	DegradedReasons    []string                      `json:"degradedReasons,omitempty"`
	StaleGeometry      bool                          `json:"staleGeometry,omitempty"`
}

// buildImagePullParams maps the agentbackend request onto the closed-schema
// rtproto image pull parameter object and validates it with rtmedia rules.
func (a *AgentRuntimeAdapter) buildImagePullParams(req agentbackend.ImageRequest) (rtproto.ImagePullParams, int, error) {
	var params rtproto.ImagePullParams
	var maxFrames int
	switch req.Kind {
	case agentbackend.ImageLatest:
		if req.Count < 0 || req.Count > 1 {
			return rtproto.ImagePullParams{}, 0, invalidParamsf("latest image request count must be 0 or 1, got %d", req.Count)
		}
		if req.WindowMs != 0 || req.EndMs != 0 || req.MaxFrames != 0 {
			return rtproto.ImagePullParams{}, 0, invalidParamsf("latest image request must not set window fields")
		}
		params = rtproto.ImagePullParams{Kind: string(rtmedia.PullKindLatest)}
		maxFrames = 1
	case agentbackend.ImageLastN:
		if req.Count <= 0 {
			return rtproto.ImagePullParams{}, 0, invalidParamsf("last_n image request count must be >= 1, got %d", req.Count)
		}
		if req.WindowMs != 0 || req.EndMs != 0 || req.MaxFrames != 0 {
			return rtproto.ImagePullParams{}, 0, invalidParamsf("last_n image request must not set window fields")
		}
		if req.Count > a.opts.MaxImageFrames {
			return rtproto.ImagePullParams{}, 0, payloadTooLargef("last_n image request count %d exceeds limit %d", req.Count, a.opts.MaxImageFrames)
		}
		params = rtproto.ImagePullParams{Kind: string(rtmedia.PullKindLastN), Count: req.Count}
		maxFrames = req.Count
	case agentbackend.ImageWindow:
		if req.Count != 0 {
			return rtproto.ImagePullParams{}, 0, invalidParamsf("window image request count must be 0, got %d", req.Count)
		}
		windowMs := req.WindowMs
		if windowMs == 0 {
			windowMs = agentbackend.DefaultImageWindowMs
		}
		maxFrames = req.MaxFrames
		if maxFrames == 0 {
			maxFrames = agentbackend.DefaultImageWindowFrames
		}
		if maxFrames > a.opts.MaxImageFrames {
			return rtproto.ImagePullParams{}, 0, payloadTooLargef("window image request maxFrames %d exceeds limit %d", maxFrames, a.opts.MaxImageFrames)
		}
		params = rtproto.ImagePullParams{
			Kind:      "window",
			WindowMs:  windowMs,
			EndMs:     req.EndMs,
			MaxFrames: maxFrames,
		}
	default:
		return rtproto.ImagePullParams{}, 0, invalidParamsf("unsupported image request kind %q", req.Kind)
	}
	if err := params.Validate(); err != nil {
		return rtproto.ImagePullParams{}, 0, &Error{
			Code:    CodeInvalidParams,
			Message: "invalid image pull params",
			Err:     joinCause(ErrInvalidParams, err),
		}
	}
	return params, maxFrames, nil
}

// RequestImages performs a turn-gated images.pull RPC and decodes either
// direct base64 frames or a chunked manifest transfer. Malformed, conflicting
// and oversized payloads are rejected with structured errors; no partial list
// is returned on error.
func (a *AgentRuntimeAdapter) RequestImages(ctx context.Context, req agentbackend.ImageRequest) ([]agentbackend.ImageRef, error) {
	result, err := a.RequestImagesResult(ctx, req)
	if err != nil {
		return nil, err
	}
	return result.Images, nil
}

// RequestImagesResult is the additive ImageResultRuntime implementation. It
// returns decoded frames plus response-level window metadata for window
// requests (including zero-frame degraded responses). Non-window requests
// always return Meta=nil to preserve existing empty semantics.
func (a *AgentRuntimeAdapter) RequestImagesResult(ctx context.Context, req agentbackend.ImageRequest) (agentbackend.ImageResult, error) {
	if a.isClosed() {
		return agentbackend.ImageResult{}, closedf("adapter is closed")
	}
	params, maxFrames, err := a.buildImagePullParams(req)
	if err != nil {
		return agentbackend.ImageResult{}, err
	}
	raw, err := a.callRaw(ctx, "images.pull", params)
	if err != nil {
		return agentbackend.ImageResult{}, err
	}
	return a.parseImagePullResponse(ctx, raw, req, params, maxFrames)
}

func (a *AgentRuntimeAdapter) parseImagePullResponse(ctx context.Context, raw json.RawMessage, req agentbackend.ImageRequest, params rtproto.ImagePullParams, requestedMax int) (agentbackend.ImageResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return agentbackend.ImageResult{}, malformedf("images.pull returned an empty response")
	}
	if trimmed[0] != '{' {
		return agentbackend.ImageResult{}, malformedf("images.pull response must be a JSON object")
	}
	var resp imagePullResponse
	if err := decodeJSONInto(raw, &resp, "images.pull response"); err != nil {
		return agentbackend.ImageResult{}, err
	}
	hasFrames := resp.Frames != nil
	hasManifest := resp.Manifest != nil
	hasChunks := resp.Chunks != nil
	if hasFrames && (hasManifest || hasChunks || resp.Resource != nil) {
		return agentbackend.ImageResult{}, malformedf("images.pull response must not mix frames and manifest/chunks")
	}
	if !hasFrames && !hasManifest && !hasChunks {
		return agentbackend.ImageResult{}, malformedf("images.pull response is missing frames or manifest")
	}
	limit := requestedMax
	if limit <= 0 {
		limit = 1
	}
	var refs []agentbackend.ImageRef
	if hasFrames {
		frames := *resp.Frames
		if err := a.checkFrameLimit(len(frames), limit); err != nil {
			return agentbackend.ImageResult{}, err
		}
		decoded, err := a.decodeDirectFrames(frames)
		if err != nil {
			return agentbackend.ImageResult{}, err
		}
		refs = applyImagePullMetadata(decoded, resp)
	} else {
		if !hasManifest || !hasChunks {
			return agentbackend.ImageResult{}, malformedf("chunked images.pull response requires both manifest and chunks")
		}
		if err := a.checkFrameLimit(len(*resp.Manifest), limit); err != nil {
			return agentbackend.ImageResult{}, err
		}
		if resp.Resource != nil {
			if len(*resp.Chunks) != 0 {
				return agentbackend.ImageResult{}, malformedf("images.pull response must not mix resource and inline chunks")
			}
			decoded, err := a.fetchChunkedResource(ctx, *resp.Manifest, resp.Resource)
			if err != nil {
				return agentbackend.ImageResult{}, err
			}
			refs = applyImagePullMetadata(decoded, resp)
		} else {
			decoded, err := a.decodeChunkedFrames(*resp.Manifest, *resp.Chunks)
			if err != nil {
				return agentbackend.ImageResult{}, err
			}
			refs = applyImagePullMetadata(decoded, resp)
		}
	}
	var guard *agentbackend.Observation
	if a.opts.NativeInput {
		g, err := a.parseObserveResponse(resp.InputGuard)
		if err != nil || g.Scope != "desktop" || g.Desktop == nil || g.Image != nil || len(g.Elements) != 0 || len(g.Desktop.Windows) != 0 || g.Text != "" {
			return agentbackend.ImageResult{}, malformedf("invalid native frame input guard")
		}
		guard = &g
	}
	return agentbackend.ImageResult{
		InputGuard: guard,
		Images:     refs,
		Meta:       imagePullMetaFor(req, params, resp),
	}, nil
}

// imagePullMetaFor builds bounded response-level metadata for window requests.
// Non-window requests return nil to preserve existing empty semantics.
func imagePullMetaFor(req agentbackend.ImageRequest, params rtproto.ImagePullParams, resp imagePullResponse) *agentbackend.ImagePullMeta {
	if req.Kind != agentbackend.ImageWindow {
		return nil
	}
	requestedMs := resp.RequestedWindowMs
	if requestedMs == 0 {
		requestedMs = params.WindowMs
	}
	endMs := resp.EndMs
	if endMs == 0 {
		endMs = params.EndMs
	}
	return &agentbackend.ImagePullMeta{
		Kind:               req.Kind,
		RequestedWindowMs:  requestedMs,
		EndMs:              endMs,
		AvailableWindowMs:  resp.AvailableWindowMs,
		OldestCapturedAtUs: resp.OldestCapturedAtUs,
		NewestCapturedAtUs: resp.NewestCapturedAtUs,
		Truncated:          resp.Truncated,
		Degraded:           resp.Degraded,
		DegradedReasons:    sanitizeDegradedReasons(resp.DegradedReasons),
		StaleGeometry:      resp.StaleGeometry,
	}
}

const (
	maxImageDegradedReasons     = 16
	maxImageDegradedReasonBytes = 64
)

// sanitizeDegradedReasons normalizes untrusted degraded-reason tokens into a
// bounded, deduplicated slice: lowercase [a-z0-9_], 1..64 bytes each, at most
// 16 entries, preserving first-seen order. Invalid/empty tokens are dropped.
func sanitizeDegradedReasons(reasons []string) []string {
	if len(reasons) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(reasons))
	out := make([]string, 0, len(reasons))
	for _, raw := range reasons {
		token := strings.ToLower(strings.TrimSpace(raw))
		if token == "" || len(token) > maxImageDegradedReasonBytes {
			continue
		}
		valid := true
		for i := 0; i < len(token); i++ {
			c := token[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		if _, dup := seen[token]; dup {
			continue
		}
		seen[token] = struct{}{}
		out = append(out, token)
		if len(out) == maxImageDegradedReasons {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyImagePullMetadata copies response-level historical-window and geometry
// metadata onto every returned frame ref. String slices are copied per ref.
func applyImagePullMetadata(refs []agentbackend.ImageRef, resp imagePullResponse) []agentbackend.ImageRef {
	for i := range refs {
		refs[i].StaleGeometry = resp.StaleGeometry
		refs[i].HistoryDegraded = resp.Degraded
		refs[i].HistoryDegradedReasons = append([]string(nil), resp.DegradedReasons...)
		refs[i].WindowRequestedMs = resp.RequestedWindowMs
		refs[i].WindowAvailableMs = resp.AvailableWindowMs
	}
	return refs
}

// fetchChunkedResource resolves a manifest that declares a session-local
// chunked resource by fetching each bounded chunk through additive
// images.chunk requests, then assembles/validates the frames with the same
// strict decoder used for inline manifest+chunks responses.
func (a *AgentRuntimeAdapter) fetchChunkedResource(ctx context.Context, manifest []rtproto.ImageManifestEntry, resource *imageResourceJSON) ([]agentbackend.ImageRef, error) {
	if resource.ResourceID == "" || len(resource.ResourceID) > maxImageResourceIDBytes {
		return nil, malformedf("images.pull resourceId is invalid")
	}
	if resource.Transport != "" && resource.Transport != "chunked" {
		return nil, malformedf("images.pull resource transport is unsupported")
	}
	if resource.ChunkCount < 0 || resource.TotalBytes < 0 {
		return nil, malformedf("images.pull resource counts must not be negative")
	}
	if resource.ChunkCount > maxImageResourceChunks {
		return nil, payloadTooLargef("images.pull resource chunkCount %d exceeds %d", resource.ChunkCount, maxImageResourceChunks)
	}
	if resource.TotalBytes > int64(a.opts.MaxImageTotalBytes) {
		return nil, payloadTooLargef("images.pull resource totalBytes %d exceeds %d", resource.TotalBytes, a.opts.MaxImageTotalBytes)
	}
	if len(manifest) == 0 {
		if resource.ChunkCount != 0 || resource.TotalBytes != 0 {
			return nil, malformedf("images.pull empty manifest has non-empty resource")
		}
		return []agentbackend.ImageRef{}, nil
	}
	totalChunks := 0
	totalBytes := int64(0)
	for i, entry := range manifest {
		expectedID := fmt.Sprintf("img_%d", i)
		if entry.TransferID != expectedID {
			return nil, malformedf("manifest transferId at index %d must be %q", i, expectedID)
		}
		if entry.ChunkCount < 0 || entry.TotalBytes < 0 {
			return nil, malformedf("manifest chunkCount and totalBytes must not be negative")
		}
		if entry.TotalBytes > a.opts.MaxImageBytes {
			return nil, payloadTooLargef("manifest frame totalBytes %d exceeds %d", entry.TotalBytes, a.opts.MaxImageBytes)
		}
		totalChunks += entry.ChunkCount
		if totalChunks > maxImageResourceChunks {
			return nil, payloadTooLargef("images.pull resource chunk count exceeds %d", maxImageResourceChunks)
		}
		totalBytes += int64(entry.TotalBytes)
		if totalBytes > int64(a.opts.MaxImageTotalBytes) {
			return nil, payloadTooLargef("manifest totalBytes exceeds %d bytes", a.opts.MaxImageTotalBytes)
		}
	}
	if resource.ChunkCount != totalChunks || resource.TotalBytes != totalBytes {
		return nil, malformedf("images.pull resource counts do not match manifest")
	}
	chunks := make([]imageChunkJSON, 0, totalChunks)
	for _, entry := range manifest {
		for chunkIndex := 0; chunkIndex < entry.ChunkCount; chunkIndex++ {
			raw, err := a.callRaw(ctx, "images.chunk", map[string]any{
				"resourceId": resource.ResourceID,
				"transferId": entry.TransferID,
				"chunkIndex": chunkIndex,
			})
			if err != nil {
				return nil, err
			}
			var chunkResp imageChunkResponse
			if err := decodeJSONInto(raw, &chunkResp, "images.chunk response"); err != nil {
				return nil, err
			}
			if chunkResp.State != "ok" || chunkResp.Chunk == nil {
				return nil, malformedf("images.chunk response is missing chunk data")
			}
			if chunkResp.ResourceID != "" && chunkResp.ResourceID != resource.ResourceID {
				return nil, malformedf("images.chunk response resourceId does not match request")
			}
			chunk := *chunkResp.Chunk
			if chunk.TransferID != entry.TransferID || chunk.ChunkIndex != chunkIndex ||
				chunk.FrameID != entry.FrameID || chunk.TotalBytes != entry.TotalBytes {
				return nil, malformedf("images.chunk response does not match manifest entry")
			}
			chunks = append(chunks, chunk)
		}
	}
	return a.decodeChunkedFrames(manifest, chunks)
}

func (a *AgentRuntimeAdapter) checkFrameLimit(count, requestedMax int) error {
	if count > a.opts.MaxImageFrames {
		return payloadTooLargef("response contains %d frames, limit is %d", count, a.opts.MaxImageFrames)
	}
	if count > requestedMax {
		return malformedf("response contains %d frames, requested at most %d", count, requestedMax)
	}
	return nil
}

func (a *AgentRuntimeAdapter) decodeDirectFrames(frames []imageFrameJSON) ([]agentbackend.ImageRef, error) {
	refs := make([]agentbackend.ImageRef, 0, len(frames))
	total := 0
	for _, frame := range frames {
		ref, err := decodeImageFrameJSON(frame, a.opts.MaxImageBytes)
		if err != nil {
			return nil, err
		}
		total += len(ref.Data)
		if total > a.opts.MaxImageTotalBytes {
			return nil, payloadTooLargef("images.pull decoded payload exceeds %d bytes", a.opts.MaxImageTotalBytes)
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func decodeImageFrameJSON(frame imageFrameJSON, maxBytes int) (agentbackend.ImageRef, error) {
	if frame.Data != "" && frame.DataBase64 != "" {
		return agentbackend.ImageRef{}, malformedf("image frame must not set both data and dataBase64")
	}
	encoded := frame.Data
	if encoded == "" {
		encoded = frame.DataBase64
	}
	if encoded == "" {
		return agentbackend.ImageRef{}, malformedf("image frame is missing base64 data")
	}
	data, err := decodeBase64Field(encoded, maxBytes, "image frame data")
	if err != nil {
		return agentbackend.ImageRef{}, err
	}
	if frame.GeometryRevision > math.MaxInt64 {
		return agentbackend.ImageRef{}, malformedf("image frame geometryRevision is out of range")
	}
	meta := rtmedia.FrameMeta{
		FrameID:          frame.FrameID,
		PtsUs:            frame.PtsUs,
		CapturedAtUs:     frame.CapturedAtUs,
		GeometryRevision: frame.GeometryRevision,
		SourceWidth:      frame.SourceWidth,
		SourceHeight:     frame.SourceHeight,
		ImageWidth:       frame.ImageWidth,
		ImageHeight:      frame.ImageHeight,
		ScalePercent:     frame.ScalePercent,
		Format:           rtmedia.ImageFormat(frame.Format),
		ByteSize:         frame.ByteSize,
		Key:              frame.Key,
		Quality:          frame.Quality,
	}
	img := rtmedia.EncodedImage{FrameMeta: meta, Data: data}
	if err := img.Validate(); err != nil {
		code := rtmedia.ErrorCode(err)
		if code == "" {
			code = "invalid_frame"
		}
		return agentbackend.ImageRef{}, &Error{
			Code:    CodeMalformedResponse,
			Message: "image frame failed validation: " + code,
			Err:     joinCause(ErrMalformedResponse, err),
		}
	}
	return imageRefFromMeta(meta, data), nil
}

type decodedImageChunk struct {
	present bool
	offset  int
	data    []byte
}

type imageChunkGroup struct {
	entry    rtproto.ImageManifestEntry
	chunks   []decodedImageChunk
	received int
}

func (a *AgentRuntimeAdapter) decodeChunkedFrames(manifest []rtproto.ImageManifestEntry, chunks []imageChunkJSON) ([]agentbackend.ImageRef, error) {
	if len(manifest) == 0 {
		if len(chunks) != 0 {
			return nil, malformedf("images.pull response contains chunks without manifest entries")
		}
		return []agentbackend.ImageRef{}, nil
	}

	groups := make([]imageChunkGroup, len(manifest))
	indexByID := make(map[string]int, len(manifest))
	totalManifestBytes := int64(0)
	for i, entry := range manifest {
		expectedID := fmt.Sprintf("img_%d", i)
		if entry.TransferID != expectedID {
			return nil, malformedf("manifest transferId at index %d must be %q", i, expectedID)
		}
		if _, dup := indexByID[entry.TransferID]; dup {
			return nil, malformedf("manifest contains duplicate transferId")
		}
		if entry.GeometryRevision > math.MaxInt64 {
			return nil, malformedf("manifest geometryRevision is out of range")
		}
		if entry.ChunkCount < 0 || entry.TotalBytes < 0 {
			return nil, malformedf("manifest chunkCount and totalBytes must not be negative")
		}
		if entry.TotalBytes > a.opts.MaxImageBytes {
			return nil, payloadTooLargef("manifest frame totalBytes %d exceeds %d", entry.TotalBytes, a.opts.MaxImageBytes)
		}
		totalManifestBytes += int64(entry.TotalBytes)
		if totalManifestBytes > int64(a.opts.MaxImageTotalBytes) {
			return nil, payloadTooLargef("manifest totalBytes exceeds %d bytes", a.opts.MaxImageTotalBytes)
		}
		groups[i] = imageChunkGroup{
			entry:  entry,
			chunks: make([]decodedImageChunk, entry.ChunkCount),
		}
		indexByID[entry.TransferID] = i
	}

	for _, chunk := range chunks {
		gi, ok := indexByID[chunk.TransferID]
		if !ok {
			return nil, malformedf("chunk references an unknown transferId")
		}
		group := &groups[gi]
		if chunk.ChunkIndex < 0 || chunk.ChunkIndex >= group.entry.ChunkCount {
			return nil, malformedf("chunkIndex is out of range for its manifest entry")
		}
		if group.chunks[chunk.ChunkIndex].present {
			return nil, malformedf("duplicate chunkIndex for a manifest entry")
		}
		if chunk.FrameID != group.entry.FrameID {
			return nil, malformedf("chunk frameId does not match its manifest entry")
		}
		if chunk.TotalBytes != group.entry.TotalBytes {
			return nil, malformedf("chunk totalBytes does not match its manifest entry")
		}
		if chunk.Data != "" && chunk.DataBase64 != "" {
			return nil, malformedf("chunk must not set both data and dataBase64")
		}
		encoded := chunk.Data
		if encoded == "" {
			encoded = chunk.DataBase64
		}
		if encoded == "" && group.entry.TotalBytes > 0 {
			return nil, malformedf("chunk is missing base64 data")
		}
		maxChunkBytes := group.entry.TotalBytes
		if maxChunkBytes <= 0 || maxChunkBytes > a.opts.MaxImageBytes {
			maxChunkBytes = a.opts.MaxImageBytes
		}
		data, err := decodeBase64Field(encoded, maxChunkBytes, "image chunk data")
		if err != nil {
			return nil, err
		}
		group.chunks[chunk.ChunkIndex] = decodedImageChunk{
			present: true,
			offset:  chunk.Offset,
			data:    data,
		}
		group.received++
	}

	refs := make([]agentbackend.ImageRef, 0, len(groups))
	totalDecoded := 0
	for i := range groups {
		group := &groups[i]
		if group.received != group.entry.ChunkCount {
			return nil, malformedf("manifest entry %q has %d of %d chunks", group.entry.TransferID, group.received, group.entry.ChunkCount)
		}
		buf := make([]byte, 0, group.entry.TotalBytes)
		for ci := 0; ci < group.entry.ChunkCount; ci++ {
			chunk := group.chunks[ci]
			if chunk.offset != len(buf) {
				return nil, malformedf("chunk offset is not contiguous for %q", group.entry.TransferID)
			}
			if len(buf)+len(chunk.data) > group.entry.TotalBytes {
				return nil, malformedf("chunk data exceeds manifest totalBytes for %q", group.entry.TransferID)
			}
			buf = append(buf, chunk.data...)
		}
		if len(buf) != group.entry.TotalBytes {
			return nil, malformedf("assembled bytes do not match manifest totalBytes for %q", group.entry.TransferID)
		}
		totalDecoded += len(buf)
		if totalDecoded > a.opts.MaxImageTotalBytes {
			return nil, payloadTooLargef("chunked payload exceeds %d decoded bytes", a.opts.MaxImageTotalBytes)
		}
		meta := group.entry.FrameMeta
		img := rtmedia.EncodedImage{FrameMeta: meta, Data: buf}
		if err := img.Validate(); err != nil {
			code := rtmedia.ErrorCode(err)
			if code == "" {
				code = "invalid_frame"
			}
			return nil, &Error{
				Code:    CodeMalformedResponse,
				Message: "chunked image frame failed validation: " + code,
				Err:     joinCause(ErrMalformedResponse, err),
			}
		}
		refs = append(refs, imageRefFromMeta(meta, buf))
	}
	return refs, nil
}

func decodeBase64Field(encoded string, maxBytes int, what string) ([]byte, error) {
	// The padded encoded length is an upper bound on any valid padded or
	// unpadded encoding of maxBytes decoded bytes, so this rejects huge
	// payloads before decoding without rejecting an exact-limit value.
	if maxBytes > 0 && len(encoded) > base64.StdEncoding.EncodedLen(maxBytes) {
		return nil, payloadTooLargef("%s exceeds %d decoded bytes", what, maxBytes)
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		data, err = base64.RawStdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return nil, malformedf("%s is not valid base64", what)
		}
	}
	if maxBytes > 0 && len(data) > maxBytes {
		return nil, payloadTooLargef("%s exceeds %d decoded bytes", what, maxBytes)
	}
	return data, nil
}

func imageRefFromMeta(meta rtmedia.FrameMeta, data []byte) agentbackend.ImageRef {
	return agentbackend.ImageRef{
		FrameID:          meta.FrameID,
		PTSus:            meta.PtsUs,
		CapturedAtUs:     meta.CapturedAtUs,
		GeometryRevision: int64(meta.GeometryRevision),
		SourceWidth:      meta.SourceWidth,
		SourceHeight:     meta.SourceHeight,
		ImageWidth:       meta.ImageWidth,
		ImageHeight:      meta.ImageHeight,
		ScalePercent:     meta.ScalePercent,
		Format:           string(meta.Format),
		Data:             data,
	}
}
