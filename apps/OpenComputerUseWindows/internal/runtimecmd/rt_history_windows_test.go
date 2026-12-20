//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func pushHistoryFrame(t *testing.T, h *rtTestHarness, meta rtmedia.FrameMeta, data []byte) {
	t.Helper()
	rt := h.server.rt
	rt.mu.Lock()
	v2, err := rt.ensureV2Locked()
	if err != nil {
		rt.mu.Unlock()
		t.Fatalf("ensureV2Locked: %v", err)
	}
	if meta.GeometryRevision == 0 {
		meta.GeometryRevision = v2.geometryRevision
	}
	if meta.SourceWidth == 0 {
		meta.SourceWidth = 128
	}
	if meta.SourceHeight == 0 {
		meta.SourceHeight = 72
	}
	if meta.ImageWidth == 0 {
		meta.ImageWidth = 64
	}
	if meta.ImageHeight == 0 {
		meta.ImageHeight = 36
	}
	if meta.ScalePercent == 0 {
		meta.ScalePercent = 50
	}
	if meta.Format == "" {
		meta.Format = rtmedia.FormatJPEG
	}
	if meta.Quality == 0 {
		meta.Quality = 70
	}
	meta.ByteSize = len(data)
	if meta.DPI == 0 {
		meta.DPI = 120
	}
	if meta.MonitorRight == 0 {
		meta.MonitorRight = 1920
	}
	if meta.MonitorBottom == 0 {
		meta.MonitorBottom = 1080
	}
	img := rtmedia.EncodedImage{FrameMeta: meta, Data: data}
	err = v2.buffer.Push(img)
	rt.mu.Unlock()
	if err != nil {
		t.Fatalf("push history frame %d: %v", meta.FrameID, err)
	}
}

func simpleHistoryFrame(frameID uint64, capturedAtUs int64) rtmedia.FrameMeta {
	return rtmedia.FrameMeta{
		FrameID:      frameID,
		PtsUs:        int64(frameID) * 1000,
		CapturedAtUs: capturedAtUs,
	}
}

func windowKeySet() []string {
	return []string{
		"requestedWindowMs",
		"endMs",
		"availableWindowMs",
		"oldestCapturedAtUs",
		"newestCapturedAtUs",
		"degraded",
		"degradedReasons",
		"staleGeometry",
	}
}

func assertWindowFields(t *testing.T, wire map[string]any, requestedWindowMs, endMs int) {
	t.Helper()
	for _, key := range windowKeySet() {
		if _, ok := wire[key]; !ok {
			t.Fatalf("window result missing %q: %#v", key, wire)
		}
	}
	if got := helperInt(wire["requestedWindowMs"]); got != int64(requestedWindowMs) {
		t.Fatalf("requestedWindowMs = %d, want %d", got, requestedWindowMs)
	}
	if got := helperInt(wire["endMs"]); got != int64(endMs) {
		t.Fatalf("endMs = %d, want %d", got, endMs)
	}
	if _, ok := wire["degradedReasons"].([]any); !ok {
		t.Fatalf("degradedReasons is %T, want array: %#v", wire["degradedReasons"], wire["degradedReasons"])
	}
	if _, ok := wire["degraded"].(bool); !ok {
		t.Fatalf("degraded is %T, want bool: %#v", wire["degraded"], wire["degraded"])
	}
	if _, ok := wire["staleGeometry"].(bool); !ok {
		t.Fatalf("staleGeometry is %T, want bool: %#v", wire["staleGeometry"], wire["staleGeometry"])
	}
}

func assertReasonsInLimitations(t *testing.T, wire map[string]any) {
	t.Helper()
	reasons, _ := wire["degradedReasons"].([]any)
	for _, raw := range reasons {
		reason, _ := raw.(string)
		if reason == "" {
			t.Fatalf("empty degraded reason in %#v", wire["degradedReasons"])
		}
		if !hasString(wire["limitations"], reason) {
			t.Fatalf("degraded reason %q missing from limitations %#v", reason, wire["limitations"])
		}
	}
}

func fetchChunkedPullFrames(t *testing.T, h *rtTestHarness, wire map[string]any) ([]map[string]any, [][]byte) {
	t.Helper()
	if _, ok := wire["frames"]; ok {
		t.Fatalf("chunked pull must not include direct frames: %#v", wire)
	}
	chunksField, ok := wire["chunks"].([]any)
	if !ok || len(chunksField) != 0 {
		t.Fatalf("chunked pull chunks = %#v, want empty array", wire["chunks"])
	}
	manifest, ok := wire["manifest"].([]any)
	if !ok || len(manifest) == 0 {
		t.Fatalf("chunked pull manifest = %#v, want non-empty array", wire["manifest"])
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
	entries := make([]map[string]any, 0, len(manifest))
	allData := make([][]byte, 0, len(manifest))
	sumChunks := 0
	sumBytes := 0
	for _, rawEntry := range manifest {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			t.Fatalf("manifest entry is %T, want object", rawEntry)
		}
		transferID, _ := entry["transferId"].(string)
		if transferID == "" {
			t.Fatalf("manifest entry missing transferId: %#v", entry)
		}
		chunkCount := int(helperInt(entry["chunkCount"]))
		if chunkCount <= 0 {
			t.Fatalf("manifest entry chunkCount = %d, want > 0", chunkCount)
		}
		sumChunks += chunkCount
		sumBytes += int(helperInt(entry["totalBytes"]))
		var assembled []byte
		for i := 0; i < chunkCount; i++ {
			id := h.send("images.chunk", map[string]any{
				"resourceId": resourceID,
				"transferId": transferID,
				"chunkIndex": i,
			})
			result, ok := h.peer.waitResult(t, id).(map[string]any)
			if !ok {
				t.Fatalf("images.chunk %s/%d result is not an object", transferID, i)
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
				t.Fatalf("images.chunk metadata mismatch: chunk=%#v assembled=%d entry=%#v", chunk, len(assembled), entry)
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
		entries = append(entries, entry)
		allData = append(allData, assembled)
	}
	if helperInt(resource["chunkCount"]) != int64(sumChunks) {
		t.Fatalf("resource chunkCount = %v, want sum of manifest chunkCount %d", resource["chunkCount"], sumChunks)
	}
	if helperInt(resource["totalBytes"]) != int64(sumBytes) {
		t.Fatalf("resource totalBytes = %v, want manifest sum %d", resource["totalBytes"], sumBytes)
	}
	return entries, allData
}

func TestV2ImagesPullWindowDirectMetadataAndEndMs(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, now-3_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(2, now-2_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(3, now-1_000_000), data)

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "window", "windowMs": 2000})
	if helperInt(wire["count"]) != 3 {
		t.Fatalf("window count = %v, want 3: %#v", wire["count"], wire)
	}
	assertWindowFields(t, wire, 2000, 0)
	if wire["degraded"] != false || wire["staleGeometry"] != false {
		t.Fatalf("fresh window degraded/stale = %v/%v, want false/false", wire["degraded"], wire["staleGeometry"])
	}
	if reasons, _ := wire["degradedReasons"].([]any); len(reasons) != 0 {
		t.Fatalf("fresh window degradedReasons = %#v, want empty", reasons)
	}
	if hasString(wire["limitations"], "history_stale_geometry") {
		t.Fatalf("fresh window unexpectedly reports stale geometry: %#v", wire["limitations"])
	}
	frames, ok := wire["frames"].([]any)
	if !ok || len(frames) != 3 {
		t.Fatalf("window frames = %#v, want 3", wire["frames"])
	}
	for i, raw := range frames {
		frame, _, _, _ := decodePullFrame(t, raw)
		if int(helperInt(frame["frameId"])) != i+1 {
			t.Fatalf("window frameIds not ascending: frame[%d]=%v", i, frame["frameId"])
		}
	}
	first := frames[0].(map[string]any)
	last := frames[2].(map[string]any)
	if helperInt(wire["oldestCapturedAtUs"]) != helperInt(first["capturedAtUs"]) ||
		helperInt(wire["newestCapturedAtUs"]) != helperInt(last["capturedAtUs"]) {
		t.Fatalf("window capturedAt boundaries = %v/%v, frames = %v/%v",
			wire["oldestCapturedAtUs"], wire["newestCapturedAtUs"], first["capturedAtUs"], last["capturedAtUs"])
	}
	if helperInt(wire["availableWindowMs"]) <= 0 {
		t.Fatalf("availableWindowMs = %v, want > 0", wire["availableWindowMs"])
	}
	stats, ok := wire["stats"].(map[string]any)
	if !ok || helperInt(stats["historyWindowMs"]) != rtmedia.DefaultHistoryWindowMs {
		t.Fatalf("window pull stats = %#v, want historyWindowMs=%d", wire["stats"], rtmedia.DefaultHistoryWindowMs)
	}

	endWire, _ := pullImagesWire(t, h, map[string]any{
		"kind":     "window",
		"windowMs": 30000,
		"endMs":    1500,
	})
	assertWindowFields(t, endWire, 30000, 1500)
	endFrames, ok := endWire["frames"].([]any)
	if !ok || len(endFrames) != 1 {
		t.Fatalf("endMs window frames = %#v, want only frame 1", endWire["frames"])
	}
	frame, _, _, _ := decodePullFrame(t, endFrames[0])
	if helperInt(frame["frameId"]) != 1 {
		t.Fatalf("endMs window frameId = %v, want 1", frame["frameId"])
	}
	if helperInt(endWire["oldestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) ||
		helperInt(endWire["newestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) {
		t.Fatalf("endMs window bounds = %v/%v, want both %v",
			endWire["oldestCapturedAtUs"], endWire["newestCapturedAtUs"], frame["capturedAtUs"])
	}
}

func TestV2ImagesPullWindowMaxFramesTruncation(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, now-3_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(2, now-2_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(3, now-1_000_000), data)

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "window", "maxFrames": 2})
	assertWindowFields(t, wire, rtmedia.DefaultHistoryWindowMs, 0)
	if wire["truncated"] != true || wire["degraded"] != true {
		t.Fatalf("maxFrames truncated/degraded = %v/%v, want true/true: %#v",
			wire["truncated"], wire["degraded"], wire)
	}
	reasons, _ := wire["degradedReasons"].([]any)
	if len(reasons) == 0 || !hasString(wire["degradedReasons"], "frames_omitted_for_max_frames") {
		t.Fatalf("maxFrames truncation missing frames_omitted_for_max_frames reason: %#v", wire)
	}
	assertReasonsInLimitations(t, wire)
	frames, ok := wire["frames"].([]any)
	if !ok || len(frames) != 2 {
		t.Fatalf("maxFrames frames = %#v, want 2", wire["frames"])
	}
	ids := make([]int, 0, 2)
	for _, raw := range frames {
		frame, _, _, _ := decodePullFrame(t, raw)
		ids = append(ids, int(helperInt(frame["frameId"])))
	}
	if ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("maxFrames returned frameIds = %v, want newest two [2 3]", ids)
	}
}

func TestV2ImagesPullWindowEmptyBufferDegraded(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "window"})
	assertWindowFields(t, wire, rtmedia.DefaultHistoryWindowMs, 0)
	if helperInt(wire["count"]) != 0 || wire["state"] != "ok" {
		t.Fatalf("empty window result = %#v", wire)
	}
	if wire["degraded"] != true {
		t.Fatalf("empty window degraded = %v, want true", wire["degraded"])
	}
	reasons, _ := wire["degradedReasons"].([]any)
	if len(reasons) == 0 {
		t.Fatalf("empty window missing degradedReasons: %#v", wire)
	}
	assertReasonsInLimitations(t, wire)
	if _, ok := wire["manifest"].([]any); !ok {
		t.Fatalf("empty window manifest shape = %#v", wire["manifest"])
	}
	if _, ok := wire["chunks"].([]any); !ok {
		t.Fatalf("empty window chunks shape = %#v", wire["chunks"])
	}
}

func TestV2ImagesPullNonWindowOmitsWindowFields(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, now-100_000), data)

	for _, params := range []map[string]any{
		{"kind": "latest"},
		{"kind": "lastN", "count": 1},
	} {
		wire, _ := pullImagesWire(t, h, params)
		if helperInt(wire["count"]) != 1 {
			t.Fatalf("non-window pull %v count = %v, want 1: %#v", params, wire["count"], wire)
		}
		for _, key := range windowKeySet() {
			if _, ok := wire[key]; ok {
				t.Fatalf("non-window pull %v unexpectedly contains %q: %#v", params, key, wire)
			}
		}
	}
}

func TestV2ImagesPullWindowMultiFrameChunkedResource(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	noisy := makeTestJPEG(t, 960, 600, 92, true)
	if len(noisy) <= 48*1024 {
		t.Fatalf("test setup: noisy JPEG %d bytes is unexpectedly small", len(noisy))
	}
	now := time.Now().UnixMicro()
	for i := uint64(1); i <= 2; i++ {
		meta := rtmedia.FrameMeta{
			FrameID:      i,
			PtsUs:        int64(i) * 1000,
			CapturedAtUs: now - int64(3-i)*1_000_000,
			SourceWidth:  1920,
			SourceHeight: 1200,
			ImageWidth:   960,
			ImageHeight:  600,
			ScalePercent: 50,
			Quality:      92,
		}
		pushHistoryFrame(t, h, meta, noisy)
	}

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "window", "windowMs": 1000})
	assertWindowFields(t, wire, 1000, 0)
	if wire["degraded"] != false || wire["staleGeometry"] != false || wire["truncated"] != false {
		t.Fatalf("window chunked flags degraded/stale/truncated = %v/%v/%v, want false/false/false",
			wire["degraded"], wire["staleGeometry"], wire["truncated"])
	}
	if helperInt(wire["count"]) != 2 {
		t.Fatalf("window chunked count = %v, want 2", wire["count"])
	}
	entries, data := fetchChunkedPullFrames(t, h, wire)
	if len(entries) != 2 || len(data) != 2 {
		t.Fatalf("window chunked entries = %d/%d, want 2/2", len(entries), len(data))
	}
	for i := range entries {
		if int(helperInt(entries[i]["frameId"])) != i+1 {
			t.Fatalf("window manifest order frameId[%d] = %v, want %d", i, entries[i]["frameId"], i+1)
		}
		if !bytes.Equal(data[i], noisy) {
			t.Fatalf("window chunked frame %d reassembly mismatch: got %d bytes, original %d", i+1, len(data[i]), len(noisy))
		}
		if int(helperInt(entries[i]["sourceWidth"])) != 1920 || int(helperInt(entries[i]["sourceHeight"])) != 1200 ||
			int(helperInt(entries[i]["imageWidth"])) != 960 || int(helperInt(entries[i]["imageHeight"])) != 600 ||
			int(helperInt(entries[i]["scalePercent"])) != 50 || int(helperInt(entries[i]["quality"])) != 92 {
			t.Fatalf("window manifest metadata mismatch for frame %d: %#v", i+1, entries[i])
		}
	}
	resource := wire["resource"].(map[string]any)
	resourceID, _ := resource["resourceId"].(string)
	if _, ok := resource["expiresAt"].(string); !ok || resourceID == "" {
		t.Fatalf("window resource descriptor missing fields: %#v", resource)
	}
}

func TestV2ImagesPullWindowDisabledByConfigure(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	_, _, helper := startV2MediaForTest(t, h)

	cfgID := h.send("media.configure", map[string]any{
		"buffer": map[string]any{"historyWindowMs": 0},
	})
	cfgRes, ok := h.peer.waitResult(t, cfgID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	requested, _ := cfgRes["requested"].(map[string]any)
	requestedBuffer, _ := requested["buffer"].(map[string]any)
	if helperInt(requestedBuffer["historyWindowMs"]) != 0 {
		t.Fatalf("requested buffer = %#v, want historyWindowMs=0", requestedBuffer)
	}
	effective, _ := cfgRes["effective"].(map[string]any)
	effectiveBuffer, _ := effective["buffer"].(map[string]any)
	if _, ok := effectiveBuffer["historyWindowMs"]; !ok || helperInt(effectiveBuffer["historyWindowMs"]) != 0 {
		t.Fatalf("effective buffer = %#v, want historyWindowMs=0", effectiveBuffer)
	}
	defaults, _ := cfgRes["defaults"].(map[string]any)
	defaultsBuffer, _ := defaults["buffer"].(map[string]any)
	if helperInt(defaultsBuffer["historyWindowMs"]) != rtmedia.DefaultHistoryWindowMs {
		t.Fatalf("defaults buffer historyWindowMs = %#v, want %d", defaultsBuffer["historyWindowMs"], rtmedia.DefaultHistoryWindowMs)
	}
	statsMap := jsonMap(t, cfgRes["stats"])
	if helperInt(statsMap["historyWindowMs"]) != 0 {
		t.Fatalf("media.configure stats historyWindowMs = %v, want 0: %#v", statsMap["historyWindowMs"], statsMap)
	}

	stateID := h.send("media.state", map[string]any{})
	stateRes, _ := h.peer.waitResult(t, stateID).(map[string]any)
	if helperInt(stateRes["historyWindowMs"]) != 0 {
		t.Fatalf("media.state historyWindowMs = %v, want 0: %#v", stateRes["historyWindowMs"], stateRes)
	}

	small := makeTestJPEG(t, 320, 180, 70, false)
	emitFakeImage(t, helper, testImageSample(1, small))

	empty, _ := pullImagesWire(t, h, map[string]any{"kind": "window"})
	assertWindowFields(t, empty, rtmedia.DefaultHistoryWindowMs, 0)
	if helperInt(empty["count"]) != 0 || empty["degraded"] != true {
		t.Fatalf("history-disabled window count/degraded = %v/%v, want 0/true: %#v",
			empty["count"], empty["degraded"], empty)
	}
	if !hasString(empty["degradedReasons"], "history_disabled") ||
		!hasString(empty["limitations"], "history_disabled") {
		t.Fatalf("history-disabled window missing history_disabled reason/limitation: %#v", empty)
	}
	assertReasonsInLimitations(t, empty)

	latest, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(latest["count"]) != 1 {
		t.Fatalf("latest after history disabled count = %v, want 1: %#v", latest["count"], latest)
	}
	frames, _ := latest["frames"].([]any)
	frame, _, _, _ := decodePullFrame(t, frames[0])
	if helperInt(frame["frameId"]) != 1 {
		t.Fatalf("latest after history disabled frameId = %v, want 1", frame["frameId"])
	}
	latestStats, _ := latest["stats"].(map[string]any)
	if helperInt(latestStats["historyWindowMs"]) != 0 {
		t.Fatalf("latest stats historyWindowMs = %v, want 0: %#v", latestStats["historyWindowMs"], latestStats)
	}
}

func TestV2ImagesPullWindowStaleGeometry(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	meta := simpleHistoryFrame(1, now-100_000)
	meta.GeometryRevision = 1
	pushHistoryFrame(t, h, meta, data)

	rt := h.server.rt
	rt.mu.Lock()
	v2, err := rt.ensureV2Locked()
	if err != nil {
		rt.mu.Unlock()
		t.Fatalf("ensureV2Locked: %v", err)
	}
	v2.geometryRevision = 2
	rt.mu.Unlock()

	wire, _ := pullImagesWire(t, h, map[string]any{"kind": "window"})
	assertWindowFields(t, wire, rtmedia.DefaultHistoryWindowMs, 0)
	if helperInt(wire["count"]) != 1 {
		t.Fatalf("stale window count = %v, want 1: %#v", wire["count"], wire)
	}
	if wire["staleGeometry"] != true || wire["degraded"] != true {
		t.Fatalf("stale window staleGeometry/degraded = %v/%v, want true/true: %#v",
			wire["staleGeometry"], wire["degraded"], wire)
	}
	if !hasString(wire["degradedReasons"], "history_stale_geometry") ||
		!hasString(wire["limitations"], "history_stale_geometry") {
		t.Fatalf("stale window missing history_stale_geometry reason/limitation: %#v", wire)
	}
	assertReasonsInLimitations(t, wire)
	frames, _ := wire["frames"].([]any)
	frame, _, _, _ := decodePullFrame(t, frames[0])
	if helperInt(frame["geometryRevision"]) != 1 {
		t.Fatalf("stale frame geometryRevision = %v, want 1", frame["geometryRevision"])
	}

	latest, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	for _, key := range windowKeySet() {
		if _, ok := latest[key]; ok {
			t.Fatalf("latest pull unexpectedly contains %q after stale window: %#v", key, latest)
		}
	}
}

func TestV2ImagesPullWindowMaxBytesDegrades(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, now-3_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(2, now-2_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(3, now-1_000_000), data)

	wire, _ := pullImagesWire(t, h, map[string]any{
		"kind":     "window",
		"maxBytes": len(data) + len(data)/2,
	})
	assertWindowFields(t, wire, rtmedia.DefaultHistoryWindowMs, 0)
	if wire["truncated"] != true || wire["degraded"] != true {
		t.Fatalf("maxBytes window truncated/degraded = %v/%v, want true/true: %#v",
			wire["truncated"], wire["degraded"], wire)
	}
	if !hasString(wire["degradedReasons"], "frames_omitted_for_max_bytes") ||
		!hasString(wire["limitations"], "frames_omitted_for_max_bytes") ||
		!hasString(wire["limitations"], "request_max_bytes_truncated") {
		t.Fatalf("maxBytes window missing omitted reason/limitation: %#v", wire)
	}
	assertReasonsInLimitations(t, wire)
	frames, _ := wire["frames"].([]any)
	if len(frames) != 1 {
		t.Fatalf("maxBytes window frames = %d, want 1", len(frames))
	}
	frame, _, _, _ := decodePullFrame(t, frames[0])
	if helperInt(frame["frameId"]) != 3 {
		t.Fatalf("maxBytes window frameId = %v, want newest 3", frame["frameId"])
	}
	if helperInt(wire["oldestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) ||
		helperInt(wire["newestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) {
		t.Fatalf("maxBytes window bounds = %v/%v, want both frame 3 capturedAtUs %v",
			wire["oldestCapturedAtUs"], wire["newestCapturedAtUs"], frame["capturedAtUs"])
	}

	zero, _ := pullImagesWire(t, h, map[string]any{"kind": "window", "maxBytes": 1})
	assertWindowFields(t, zero, rtmedia.DefaultHistoryWindowMs, 0)
	if helperInt(zero["count"]) != 0 || zero["truncated"] != true || zero["degraded"] != true {
		t.Fatalf("maxBytes-zero window count/truncated/degraded = %v/%v/%v, want 0/true/true: %#v",
			zero["count"], zero["truncated"], zero["degraded"], zero)
	}
	if !hasString(zero["degradedReasons"], "frames_omitted_for_max_bytes") ||
		!hasString(zero["limitations"], "frames_omitted_for_max_bytes") {
		t.Fatalf("maxBytes-zero window missing frames_omitted_for_max_bytes: %#v", zero)
	}
	if frames, ok := zero["frames"].([]any); !ok || len(frames) != 0 {
		t.Fatalf("maxBytes-zero window frames = %#v, want empty direct array", zero["frames"])
	}
	if helperInt(zero["oldestCapturedAtUs"]) != 0 || helperInt(zero["newestCapturedAtUs"]) != 0 {
		t.Fatalf("maxBytes-zero window bounds = %v/%v, want 0/0",
			zero["oldestCapturedAtUs"], zero["newestCapturedAtUs"])
	}
}

func TestV2ImagesPullWindowCombinedMaxFramesMaxBytes(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	data := makeTestJPEG(t, 64, 36, 70, false)
	now := time.Now().UnixMicro()
	pushHistoryFrame(t, h, simpleHistoryFrame(1, now-3_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(2, now-2_000_000), data)
	pushHistoryFrame(t, h, simpleHistoryFrame(3, now-1_000_000), data)

	wire, _ := pullImagesWire(t, h, map[string]any{
		"kind":      "window",
		"maxFrames": 2,
		"maxBytes":  len(data) + len(data)/2,
	})
	assertWindowFields(t, wire, rtmedia.DefaultHistoryWindowMs, 0)
	if wire["truncated"] != true || wire["degraded"] != true {
		t.Fatalf("combined maxFrames/maxBytes truncated/degraded = %v/%v, want true/true: %#v",
			wire["truncated"], wire["degraded"], wire)
	}
	for _, reason := range []string{"frames_omitted_for_max_frames", "frames_omitted_for_max_bytes"} {
		if !hasString(wire["degradedReasons"], reason) || !hasString(wire["limitations"], reason) {
			t.Fatalf("combined window missing reason/limitation %q: %#v", reason, wire)
		}
	}
	assertReasonsInLimitations(t, wire)
	frames, _ := wire["frames"].([]any)
	if len(frames) != 1 {
		t.Fatalf("combined window frames = %d, want 1", len(frames))
	}
	frame, _, _, _ := decodePullFrame(t, frames[0])
	if helperInt(frame["frameId"]) != 3 {
		t.Fatalf("combined window frameId = %v, want newest 3", frame["frameId"])
	}
	if helperInt(wire["oldestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) ||
		helperInt(wire["newestCapturedAtUs"]) != helperInt(frame["capturedAtUs"]) {
		t.Fatalf("combined window bounds = %v/%v, want both frame 3 capturedAtUs %v",
			wire["oldestCapturedAtUs"], wire["newestCapturedAtUs"], frame["capturedAtUs"])
	}
}

func TestV2ControlPauseClearsHistoryWindowAndChunkResource(t *testing.T) {
	h := newRTTestHarness(t)
	initV2AndStartSession(t, h)
	noisy := makeTestJPEG(t, 960, 600, 92, true)
	if len(noisy) <= 48*1024 {
		t.Fatalf("test setup: noisy JPEG %d bytes is unexpectedly small", len(noisy))
	}
	now := time.Now().UnixMicro()
	for i := uint64(1); i <= 2; i++ {
		meta := rtmedia.FrameMeta{
			FrameID:      i,
			PtsUs:        int64(i) * 1000,
			CapturedAtUs: now - int64(3-i)*1_000_000,
			SourceWidth:  1920,
			SourceHeight: 1200,
			ImageWidth:   960,
			ImageHeight:  600,
			ScalePercent: 50,
			Quality:      92,
		}
		pushHistoryFrame(t, h, meta, noisy)
	}

	preWire, _ := pullImagesWire(t, h, map[string]any{"kind": "window", "windowMs": 1000})
	entries, _ := fetchChunkedPullFrames(t, h, preWire)
	resource, ok := preWire["resource"].(map[string]any)
	if !ok {
		t.Fatalf("pre-pause window pull missing chunked resource: %#v", preWire)
	}
	oldResourceID, _ := resource["resourceId"].(string)
	oldTransferID, _ := entries[0]["transferId"].(string)
	if oldResourceID == "" || oldTransferID == "" {
		t.Fatalf("pre-pause resource metadata missing: resource=%#v entry=%#v", resource, entries[0])
	}

	rt := h.server.rt
	rt.mu.Lock()
	if rt.v2 == nil {
		rt.mu.Unlock()
		t.Fatal("v2 state unexpectedly nil before control.pause")
	}
	geomBefore := rt.v2.geometryRevision
	rt.mu.Unlock()

	pauseID := h.send("control.pause", map[string]any{
		"commandId": "pause-history",
		"reason":    "host audit",
	})
	pauseRes, ok := h.peer.waitResult(t, pauseID).(map[string]any)
	if !ok {
		t.Fatal("control.pause result is not an object")
	}
	if pauseRes["execution"] != "paused" || pauseRes["phase"] != "paused" {
		t.Fatalf("control.pause execution/phase = %v/%v, want paused/paused: %#v",
			pauseRes["execution"], pauseRes["phase"], pauseRes)
	}

	rt.mu.Lock()
	geomAfter := rt.v2.geometryRevision
	rt.mu.Unlock()
	if geomAfter != geomBefore {
		t.Fatalf("control.pause changed geometryRevision from %d to %d, want unchanged", geomBefore, geomAfter)
	}

	windowWire, _ := pullImagesWire(t, h, map[string]any{"kind": "window"})
	assertWindowFields(t, windowWire, rtmedia.DefaultHistoryWindowMs, 0)
	if helperInt(windowWire["count"]) != 0 || windowWire["degraded"] != true {
		t.Fatalf("post-pause window count/degraded = %v/%v, want 0/true: %#v",
			windowWire["count"], windowWire["degraded"], windowWire)
	}
	if !hasString(windowWire["degradedReasons"], "history_empty") ||
		!hasString(windowWire["limitations"], "history_empty") {
		t.Fatalf("post-pause window missing history_empty reason/limitation: %#v", windowWire)
	}
	assertReasonsInLimitations(t, windowWire)
	if frames, ok := windowWire["frames"].([]any); ok && len(frames) != 0 {
		t.Fatalf("post-pause window returned pre-pause frames: %#v", frames)
	}

	latestWire, _ := pullImagesWire(t, h, map[string]any{"kind": "latest"})
	if helperInt(latestWire["count"]) != 0 {
		t.Fatalf("post-pause latest count = %v, want 0: %#v", latestWire["count"], latestWire)
	}
	if frames, ok := latestWire["frames"].([]any); ok && len(frames) != 0 {
		t.Fatalf("post-pause latest returned pre-pause frames: %#v", frames)
	}

	oldChunkID := h.send("images.chunk", map[string]any{
		"resourceId": oldResourceID,
		"transferId": oldTransferID,
		"chunkIndex": 0,
	})
	chunkErr := h.peer.waitError(t, oldChunkID)
	if chunkErr == nil || chunkErr.OcuCode != "images/unavailable" {
		t.Fatalf("post-pause images.chunk old resource error = %#v, want images/unavailable", chunkErr)
	}

	stateID := h.send("session.state", map[string]any{})
	stateRes, ok := h.peer.waitResult(t, stateID).(map[string]any)
	if !ok {
		t.Fatal("session.state result is not an object")
	}
	if stateRes["execution"] != "paused" || stateRes["phase"] != "paused" {
		t.Fatalf("session.state execution/phase after pulls = %v/%v, want paused/paused: %#v",
			stateRes["execution"], stateRes["phase"], stateRes)
	}
}
