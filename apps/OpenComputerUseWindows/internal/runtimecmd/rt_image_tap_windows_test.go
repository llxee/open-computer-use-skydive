//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/helperipc"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func makeTestJPEG(t *testing.T, w, h, quality int, noisy bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	seed := uint32(0x12345678)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c color.RGBA
			if noisy {
				seed = seed*1664525 + 1013904223
				c = color.RGBA{R: uint8(seed >> 24), G: uint8(seed >> 16), B: uint8(seed >> 8), A: 255}
			} else {
				c = color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 96, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("generate test JPEG: %v", err)
	}
	return buf.Bytes()
}

func testImageSample(frameID uint64, data []byte) helperipc.ImageSample {
	return helperipc.ImageSample{
		FrameID:          frameID,
		PtsUs:            frameID * 100000,
		CapturedAtUs:     frameID * 100000,
		GeometryRevision: 1,
		SourceWidth:      640,
		SourceHeight:     360,
		ImageWidth:       320,
		ImageHeight:      180,
		MonitorLeft:      0,
		MonitorTop:       0,
		MonitorRight:     1920,
		MonitorBottom:    1080,
		DPI:              120,
		ScalePercent:     50,
		Format:           helperipc.ImageFormatJPEG,
		Quality:          80,
		DroppedImages:    2,
		Data:             data,
	}
}

func TestV2MediaConfigureBufferMinFpsAppliesToImageTap(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{
		"maxFps": 10,
		"buffer": map[string]any{"bufferMinFps": 4},
	})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if applied, _ := cfgRes["appliedToCapture"].(bool); !applied {
		t.Fatalf("bufferMinFps/maxFps configure appliedToCapture = %v, want true: %#v", cfgRes["appliedToCapture"], cfgRes)
	}
	helper.mu.Lock()
	calls := len(helper.configureCalls)
	var last helperipc.CaptureConfigureOptions
	if calls > 0 {
		last = helper.configureCalls[calls-1]
	}
	helper.mu.Unlock()
	if calls != 1 || last.MaxFps == nil || *last.MaxFps != 10 || last.BufferMinFps == nil || *last.BufferMinFps != 4 {
		t.Fatalf("helper capture.configure options = calls:%d %#v, want maxFps=10 bufferMinFps=4", calls, last)
	}
	actual, _ := cfgRes["actual"].(map[string]any)
	if helperInt(actual["maxFps"]) != 10 || helperInt(actual["bufferMinFps"]) != 4 {
		t.Fatalf("media.configure actual = %#v, want maxFps=10 bufferMinFps=4", actual)
	}
}

func emitFakeImage(t *testing.T, helper *fakeHelper, sample helperipc.ImageSample) {
	t.Helper()
	helper.mu.Lock()
	onImage := helper.opts.OnImage
	helper.mu.Unlock()
	if onImage == nil {
		t.Fatal("helper options missing OnImage callback")
	}
	onImage(sample)
}

// pullImagesWire sends images.pull and returns the JSON-normalized result plus
// the exact JSON result byte length, asserting it fits the control-message cap.
func pullImagesWire(t *testing.T, h *rtTestHarness, params map[string]any) (map[string]any, int) {
	t.Helper()
	id := h.send("images.pull", params)
	rawResult, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatalf("images.pull result is not an object")
	}
	raw, err := json.Marshal(rawResult)
	if err != nil {
		t.Fatalf("marshal images.pull result: %v", err)
	}
	if len(raw) > MaxControlMessageBytes {
		t.Fatalf("images.pull JSON length = %d, exceeds control budget %d", len(raw), MaxControlMessageBytes)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("unmarshal images.pull wire result: %v", err)
	}
	return wire, len(raw)
}

func decodePullFrame(t *testing.T, raw any) (map[string]any, []byte, int, int) {
	t.Helper()
	frame, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("frame is %T, want object", raw)
	}
	encoded, ok := frame["data"].(string)
	if !ok || encoded == "" {
		t.Fatalf("frame missing data base64 string: %#v", frame)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("frame data is not valid base64: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("frame data is not a complete valid JPEG: %v", err)
	}
	if int(helperInt(frame["byteSize"])) != len(data) {
		t.Fatalf("byteSize = %v, decoded len = %d", frame["byteSize"], len(data))
	}
	if int(helperInt(frame["imageWidth"])) != cfg.Width || int(helperInt(frame["imageHeight"])) != cfg.Height {
		t.Fatalf("frame metadata image size %vx%v != JPEG %dx%d", frame["imageWidth"], frame["imageHeight"], cfg.Width, cfg.Height)
	}
	return frame, data, cfg.Width, cfg.Height
}

// fetchChunkedPullFrame checks a manifest-only images.pull response carrying a
// chunked resource descriptor, fetches every chunk through images.chunk within
// the control budget, and returns the assembled manifest entry and bytes.
func fetchChunkedPullFrame(t *testing.T, h *rtTestHarness, wire map[string]any) (map[string]any, []byte) {
	t.Helper()
	if _, ok := wire["frames"]; ok {
		t.Fatalf("chunked pull must not include direct frames: %#v", wire)
	}
	chunksField, ok := wire["chunks"].([]any)
	if !ok || len(chunksField) != 0 {
		t.Fatalf("chunked pull chunks = %#v, want empty array", wire["chunks"])
	}
	manifest, ok := wire["manifest"].([]any)
	if !ok || len(manifest) != 1 {
		t.Fatalf("chunked pull manifest = %#v, want one entry", wire["manifest"])
	}
	entry, ok := manifest[0].(map[string]any)
	if !ok {
		t.Fatalf("manifest entry is %T, want object", manifest[0])
	}
	resource, ok := wire["resource"].(map[string]any)
	if !ok {
		t.Fatalf("chunked pull resource = %#v", wire["resource"])
	}
	resourceID, _ := resource["resourceId"].(string)
	if resourceID == "" || resource["transport"] != "chunked" ||
		helperInt(resource["chunkSizeBytes"]) != rtproto.ImageResourceChunkBytes {
		t.Fatalf("chunked resource descriptor = %#v", resource)
	}
	transferID, _ := entry["transferId"].(string)
	chunkCount := int(helperInt(entry["chunkCount"]))
	if chunkCount <= 0 || helperInt(resource["chunkCount"]) != int64(chunkCount) ||
		helperInt(resource["totalBytes"]) != helperInt(entry["totalBytes"]) {
		t.Fatalf("manifest/resource counts mismatch: entry=%#v resource=%#v", entry, resource)
	}
	var assembled []byte
	for i := 0; i < chunkCount; i++ {
		id := h.send("images.chunk", map[string]any{
			"resourceId": resourceID,
			"transferId": transferID,
			"chunkIndex": i,
		})
		result, ok := h.peer.waitResult(t, id).(map[string]any)
		if !ok {
			t.Fatalf("images.chunk %d result is not an object", i)
		}
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatalf("marshal images.chunk result: %v", err)
		}
		if len(raw) > MaxControlMessageBytes {
			t.Fatalf("images.chunk JSON length = %d, exceeds control budget %d", len(raw), MaxControlMessageBytes)
		}
		if result["state"] != "ok" || result["resourceId"] != resourceID {
			t.Fatalf("images.chunk result = %#v", result)
		}
		chunk, ok := result["chunk"].(map[string]any)
		if !ok {
			t.Fatalf("images.chunk chunk = %#v", result["chunk"])
		}
		if chunk["transferId"] != transferID || helperInt(chunk["chunkIndex"]) != int64(i) ||
			helperInt(chunk["frameId"]) != helperInt(entry["frameId"]) ||
			helperInt(chunk["totalBytes"]) != helperInt(entry["totalBytes"]) ||
			helperInt(chunk["offset"]) != int64(len(assembled)) {
			t.Fatalf("images.chunk metadata mismatch: chunk=%#v assembled=%d", chunk, len(assembled))
		}
		encoded, _ := chunk["data"].(string)
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("images.chunk data base64: %v", err)
		}
		if len(data) > rtproto.ImageResourceChunkBytes {
			t.Fatalf("images.chunk decoded length %d exceeds %d", len(data), rtproto.ImageResourceChunkBytes)
		}
		assembled = append(assembled, data...)
	}
	if len(assembled) != int(helperInt(entry["totalBytes"])) || len(assembled) != int(helperInt(entry["byteSize"])) {
		t.Fatalf("assembled bytes = %d, manifest totalBytes=%v byteSize=%v", len(assembled), entry["totalBytes"], entry["byteSize"])
	}
	return entry, assembled
}

func hasString(values any, want string) bool {
	list, ok := values.([]any)
	if !ok {
		if ss, ok2 := values.([]string); ok2 {
			for _, s := range ss {
				if s == want {
					return true
				}
			}
		}
		return false
	}
	for _, v := range list {
		if s, ok := v.(string); ok && s == want {
			return true
		}
	}
	return false
}

func TestV2ImageTapStartOptionsAndDirectPull(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	helper.mu.Lock()
	startOpts := helper.lastStartOptions
	helper.mu.Unlock()
	if startOpts["imageTap"] != true || helperInt(startOpts["bufferMinFps"]) != 5 ||
		helperInt(startOpts["imageTapQuality"]) != 85 || helperInt(startOpts["imageTapMaxBytes"]) != 524288 {
		t.Fatalf("v0.2 CaptureStart image tap options = %#v", startOpts)
	}

	jpegData := makeTestJPEG(t, 320, 180, 80, false)
	emitFakeImage(t, helper, testImageSample(1, jpegData))

	wire, size := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if wire["state"] != "ok" || helperInt(wire["count"]) != 1 {
		t.Fatalf("images.pull result = %#v", wire)
	}
	if _, ok := wire["manifest"]; ok {
		t.Fatalf("direct frames response must not include manifest: %#v", wire)
	}
	if _, ok := wire["chunks"]; ok {
		t.Fatalf("direct frames response must not include chunks: %#v", wire)
	}
	frames, ok := wire["frames"].([]any)
	if !ok || len(frames) != 1 {
		t.Fatalf("frames = %#v, want one frame", wire["frames"])
	}
	frame, data, w, hgt := decodePullFrame(t, frames[0])
	if !bytes.Equal(data, jpegData) || w != 320 || hgt != 180 {
		t.Fatalf("direct frame data mismatch: size=%d dims=%dx%d (json len=%d)", len(data), w, hgt, size)
	}
	if int(helperInt(frame["frameId"])) != 1 || int(helperInt(frame["geometryRevision"])) < 1 ||
		int(helperInt(frame["sourceWidth"])) != 640 || int(helperInt(frame["sourceHeight"])) != 360 ||
		int(helperInt(frame["scalePercent"])) != 50 || frame["format"] != "jpeg" ||
		int(helperInt(frame["quality"])) != 80 || int(helperInt(frame["dpi"])) != 120 ||
		int(helperInt(frame["monitorRight"])) != 1920 || int(helperInt(frame["monitorBottom"])) != 1080 {
		t.Fatalf("direct frame metadata = %#v", frame)
	}
	if !hasString(wire["limitations"], "overlay_exclusion_unverified") ||
		hasString(wire["limitations"], "chunked_resource_not_wired") ||
		hasString(wire["limitations"], "image_tap_not_wired") {
		t.Fatalf("images.pull limitations = %#v", wire["limitations"])
	}
	stats, _ := wire["stats"].(map[string]any)
	if helperInt(stats["images"]) != 1 {
		t.Fatalf("stats = %#v, want 1 buffered image", stats)
	}
	tapStats, _ := wire["tapStats"].(map[string]any)
	if helperInt(tapStats["accepted"]) != 1 || helperInt(tapStats["helperDropped"]) != 2 {
		t.Fatalf("tapStats = %#v", tapStats)
	}
}

func TestV2ImagesPullOversizedFrameUsesChunkedResource(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	noisy := makeTestJPEG(t, 960, 600, 92, true)
	if len(noisy) <= 48*1024 {
		t.Fatalf("test setup: noisy JPEG %d bytes is unexpectedly small", len(noisy))
	}
	sample := testImageSample(7, noisy)
	sample.SourceWidth = 1920
	sample.SourceHeight = 1200
	sample.ImageWidth = 960
	sample.ImageHeight = 600
	sample.ScalePercent = 50
	sample.Quality = 92
	emitFakeImage(t, helper, sample)

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(wire["count"]) != 1 {
		t.Fatalf("chunked pull count = %v, want 1", wire["count"])
	}
	entry, data := fetchChunkedPullFrame(t, h, wire)
	if !bytes.Equal(data, noisy) {
		t.Fatalf("chunked resource reassembly mismatch: got %d bytes, original %d bytes", len(data), len(noisy))
	}
	if int(helperInt(entry["sourceWidth"])) != 1920 || int(helperInt(entry["sourceHeight"])) != 1200 ||
		int(helperInt(entry["scalePercent"])) != 50 || int(helperInt(entry["frameId"])) != 7 ||
		int(helperInt(entry["quality"])) != 92 {
		t.Fatalf("chunked manifest metadata lost identity/source fields: %#v", entry)
	}
	if hasString(wire["limitations"], "chunked_resource_not_wired") ||
		hasString(wire["limitations"], "image_reencoded_for_control_budget") ||
		!hasString(wire["limitations"], "overlay_exclusion_unverified") {
		t.Fatalf("chunked pull limitations = %#v", wire["limitations"])
	}

	resource := wire["resource"].(map[string]any)
	resourceID, _ := resource["resourceId"].(string)
	transferID, _ := entry["transferId"].(string)
	chunkCount := int(helperInt(entry["chunkCount"]))
	badResourceID := h.send("images.chunk", map[string]any{
		"resourceId": "imgres_bogus", "transferId": transferID, "chunkIndex": 0,
	})
	if rtErr := h.peer.waitError(t, badResourceID); rtErr == nil || rtErr.OcuCode != "images/unavailable" {
		t.Fatalf("unknown resource error = %#v", rtErr)
	}
	badChunkID := h.send("images.chunk", map[string]any{
		"resourceId": resourceID, "transferId": transferID, "chunkIndex": chunkCount,
	})
	if rtErr := h.peer.waitError(t, badChunkID); rtErr == nil || rtErr.OcuCode != "images/unavailable" {
		t.Fatalf("out-of-range chunk error = %#v", rtErr)
	}
	badParamsID := h.send("images.chunk", map[string]any{"resourceId": resourceID})
	if rtErr := h.peer.waitError(t, badParamsID); rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
		t.Fatalf("invalid chunk params error = %#v", rtErr)
	}

	// A newer pull replaces the session-local resource; the old id expires.
	wire2, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	resource2 := wire2["resource"].(map[string]any)
	resource2ID, _ := resource2["resourceId"].(string)
	if resource2ID == "" || resource2ID == resourceID {
		t.Fatalf("new pull resourceId = %q, previous %q", resource2ID, resourceID)
	}
	oldResourceID := h.send("images.chunk", map[string]any{
		"resourceId": resourceID, "transferId": transferID, "chunkIndex": 0,
	})
	if rtErr := h.peer.waitError(t, oldResourceID); rtErr == nil || rtErr.OcuCode != "images/unavailable" {
		t.Fatalf("replaced resource error = %#v", rtErr)
	}

	// media.stop clears the active chunk resource.
	stopID := h.send("media.stop", map[string]any{"commandId": "stop-chunk-resource"})
	if _, ok := h.peer.waitResult(t, stopID).(map[string]any); !ok {
		t.Fatalf("media.stop result missing")
	}
	afterStopID := h.send("images.chunk", map[string]any{
		"resourceId": resource2ID, "transferId": transferID, "chunkIndex": 0,
	})
	if rtErr := h.peer.waitError(t, afterStopID); rtErr == nil || rtErr.OcuCode != "images/unavailable" {
		t.Fatalf("cleared chunk resource error = %#v", rtErr)
	}
}

func TestV2ImagesPullMultipleFramesBudgetDropsOldest(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	noisy := makeTestJPEG(t, 960, 600, 92, true)
	for i := uint64(1); i <= 2; i++ {
		sample := testImageSample(i, noisy)
		sample.SourceWidth = 1920
		sample.SourceHeight = 1200
		sample.ImageWidth = 960
		sample.ImageHeight = 600
		sample.ScalePercent = 50
		sample.Quality = 92
		emitFakeImage(t, helper, sample)
		time.Sleep(45 * time.Millisecond)
	}

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "lastN", "count": 2})
	if frames, ok := wire["frames"].([]any); ok {
		if len(frames) == 0 || len(frames) > 2 {
			t.Fatalf("lastN frames = %#v", wire["frames"])
		}
		for _, rawFrame := range frames {
			decodePullFrame(t, rawFrame)
		}
		lastFrame := frames[len(frames)-1].(map[string]any)
		if int(helperInt(lastFrame["frameId"])) != 2 {
			t.Fatalf("newest frame not retained: %#v", lastFrame)
		}
		if len(frames) == 1 {
			if wire["truncated"] != true || !hasString(wire["limitations"], "frames_omitted_for_control_budget") {
				t.Fatalf("omitted oldest frame must set truncated + limitation: %#v", wire)
			}
		}
		return
	}
	// The newest frame alone exceeds the direct base64 budget; the oldest was
	// omitted and the newest is preserved exactly in a chunked resource.
	entry, data := fetchChunkedPullFrame(t, h, wire)
	if !bytes.Equal(data, noisy) {
		t.Fatalf("multi-frame chunked fallback lost newest frame bytes")
	}
	if helperInt(entry["frameId"]) != 2 {
		t.Fatalf("newest chunked frame = %#v", entry)
	}
	if wire["truncated"] != true || !hasString(wire["limitations"], "frames_omitted_for_control_budget") {
		t.Fatalf("omitted oldest frame must set truncated + limitation: %#v", wire)
	}
}

func TestV2ImageBufferBoundedEvictionPauseAndInvalidFrames(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{
		"buffer": map[string]any{
			"maxBufferImages": 2,
			"maxBufferBytes":  4 * 1024 * 1024,
			"maxFrameAgeMs":   0,
		},
	})
	if _, ok := h.peer.waitResult(t, cfgID).(map[string]any); !ok {
		t.Fatalf("media.configure result is not an object")
	}
	small := makeTestJPEG(t, 64, 36, 70, false)
	for i := uint64(1); i <= 3; i++ {
		emitFakeImage(t, helper, testImageSample(i, small))
		time.Sleep(45 * time.Millisecond)
	}
	// Invalid frame metadata must be dropped without corrupting the buffer.
	bad := testImageSample(99, small)
	bad.ScalePercent = 12
	emitFakeImage(t, helper, bad)
	time.Sleep(45 * time.Millisecond)

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "lastN", "count": 5})
	frames, _ := wire["frames"].([]any)
	if len(frames) != 2 {
		t.Fatalf("bounded buffer frames = %d, want 2: %#v", len(frames), wire)
	}
	first := frames[0].(map[string]any)
	second := frames[1].(map[string]any)
	if int(helperInt(first["frameId"])) != 2 || int(helperInt(second["frameId"])) != 3 {
		t.Fatalf("bounded buffer frameIds = %v,%v want 2,3", first["frameId"], second["frameId"])
	}
	stats, _ := wire["stats"].(map[string]any)
	if helperInt(stats["evictedByCount"]) != 1 {
		t.Fatalf("stats evictedByCount = %#v, want 1", stats["evictedByCount"])
	}
	tapStats, _ := wire["tapStats"].(map[string]any)
	if helperInt(tapStats["invalid"]) != 1 {
		t.Fatalf("tapStats invalid = %#v, want 1", tapStats["invalid"])
	}

	// While capture is paused for a confirmation dialog, image frames are
	// suppressed and the buffer is cleared; after resume new frames ingest.
	rt := h.server.rt
	rt.pauseCaptureForConfirm()
	emitFakeImage(t, helper, testImageSample(4, small))
	empty, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(empty["count"]) != 0 {
		t.Fatalf("paused session returned images: %#v", empty)
	}
	if _, ok := empty["manifest"].([]any); !ok {
		t.Fatalf("empty pull must keep manifest array shape: %#v", empty)
	}
	tapStats, _ = empty["tapStats"].(map[string]any)
	if helperInt(tapStats["suppressed"]) < 1 {
		t.Fatalf("paused frame not counted suppressed: %#v", tapStats)
	}
	rt.mu.Lock()
	rt.releaseConfirmCaptureLocked()
	rt.mu.Unlock()
	waitUntilRT(t, 3*time.Second, "capture resume for image tap", func() bool {
		helper.mu.Lock()
		defer helper.mu.Unlock()
		if helper.startCalls < 2 {
			return false
		}
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return !rt.captureResumeInFlight
	})
	emitFakeImage(t, helper, testImageSample(5, small))
	pulled, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(pulled["count"]) != 1 {
		t.Fatalf("post-resume pull count = %v, want 1", pulled["count"])
	}
	frames = pulled["frames"].([]any)
	if int(helperInt(frames[0].(map[string]any)["frameId"])) != 5 {
		t.Fatalf("post-resume frame = %#v", frames[0])
	}

	// media.stop clears the buffer and stops ingestion.
	stopID := h.send("media.stop", map[string]any{"commandId": "stop-images"})
	if _, ok := h.peer.waitResult(t, stopID).(map[string]any); !ok {
		t.Fatalf("media.stop result missing")
	}
	emitFakeImage(t, helper, testImageSample(6, small))
	afterStop, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(afterStop["count"]) != 0 {
		t.Fatalf("images pulled after media.stop: %#v", afterStop)
	}
}
