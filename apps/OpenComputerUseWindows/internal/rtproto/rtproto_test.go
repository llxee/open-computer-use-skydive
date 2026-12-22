package rtproto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"
)

func intPtr(v int) *int { return &v }

func mustMap(t *testing.T, v any, path string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want map[string]any", path, v)
	}
	return m
}

func mustInt(t *testing.T, m map[string]any, key, path string) int {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("%s.%s is missing", path, key)
	}
	n, ok := v.(int)
	if !ok {
		t.Fatalf("%s.%s is %T, want int", path, key, v)
	}
	return n
}

func mustString(t *testing.T, m map[string]any, key, path string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("%s.%s is missing", path, key)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s.%s is %T, want string", path, key, v)
	}
	return s
}

func TestNegotiateVersion(t *testing.T) {
	if SpecVersionV1 != "0.1" || SpecVersionV2 != "0.2" {
		t.Fatalf("constant mismatch: v1=%q v2=%q", SpecVersionV1, SpecVersionV2)
	}
	if Profile != "io.opencomputeruse/realtime/v1" {
		t.Fatalf("Profile = %q", Profile)
	}

	accepted := []struct {
		in   string
		want string
	}{
		{"0.1", "0.1"},
		{"0.2", "0.2"},
	}
	for _, tc := range accepted {
		got, ok := NegotiateVersion(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("NegotiateVersion(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}

	rejected := []string{
		"", " ", "0", "0.3", "0.10", "0.20", "1.0", "1", "v0.1", "v0.2",
		" 0.1", "0.1 ", "0.2\n", "0.1.0", "0.2.0", "00.2", "0.2\x00",
	}
	for _, in := range rejected {
		got, ok := NegotiateVersion(in)
		if ok || got != "" {
			t.Fatalf("NegotiateVersion(%q) = (%q, %v), want (\"\", false)", in, got, ok)
		}
	}
}

func TestExtensionCapabilities(t *testing.T) {
	caps := ExtensionCapabilities()
	capsAgain := ExtensionCapabilities()
	if !reflect.DeepEqual(caps, capsAgain) {
		t.Fatal("ExtensionCapabilities is not deterministic")
	}

	if got := mustString(t, caps, "specVersion", "caps"); got != SpecVersionV2 {
		t.Fatalf("specVersion = %q, want %q", got, SpecVersionV2)
	}
	if MaxControlMessageBytes != 65536 {
		t.Fatalf("MaxControlMessageBytes = %d, want 65536", MaxControlMessageBytes)
	}
	if got := mustInt(t, caps, "maxControlMessageBytes", "caps"); got != 65536 {
		t.Fatalf("maxControlMessageBytes = %d, want 65536", got)
	}

	realtimeCaps := mustMap(t, caps["realtime"], "caps.realtime")
	if got := mustString(t, realtimeCaps, "status", "realtime"); got != "degraded" {
		t.Fatalf("realtime.status = %q", got)
	}
	if got := mustString(t, realtimeCaps, "reason", "realtime"); got != "not_configured" {
		t.Fatalf("realtime.reason = %q", got)
	}
	if got := mustString(t, realtimeCaps, "transport", "realtime"); got != "ws" {
		t.Fatalf("realtime.transport = %q", got)
	}
	if providers, ok := realtimeCaps["providers"].([]string); !ok || !reflect.DeepEqual(providers, []string{"moss-live", "gemini"}) {
		t.Fatalf("realtime.providers = %#v", realtimeCaps["providers"])
	}
	for _, key := range []string{"audioInput", "audioOutput"} {
		if enabled, ok := realtimeCaps[key].(bool); !ok || enabled {
			t.Fatalf("realtime.%s = %#v, want false", key, realtimeCaps[key])
		}
	}
	realtimeVideo := mustMap(t, realtimeCaps["videoInput"], "caps.realtime.videoInput")
	if got := mustString(t, realtimeVideo, "status", "realtime.videoInput"); got != "degraded" {
		t.Fatalf("realtime.videoInput.status = %q", got)
	}
	if codecs, ok := realtimeVideo["codecs"].([]string); !ok || !reflect.DeepEqual(codecs, []string{"h264_annexb", "jpeg"}) {
		t.Fatalf("realtime.videoInput.codecs = %#v", realtimeVideo["codecs"])
	}
	if duplex, ok := realtimeVideo["duplex"].(bool); !ok || duplex {
		t.Fatalf("realtime.videoInput.duplex = %#v, want false", realtimeVideo["duplex"])
	}
	realtimeTools := mustMap(t, realtimeCaps["tools"], "caps.realtime.tools")
	if names, ok := realtimeTools["names"].([]string); !ok || !reflect.DeepEqual(names, []string{"ocu_run_task", "ocu_get_status", "ocu_stop"}) {
		t.Fatalf("realtime.tools.names = %#v", realtimeTools["names"])
	}
	if got := mustInt(t, realtimeCaps, "maxSessionMinutes", "realtime"); got != 60 {
		t.Fatalf("realtime.maxSessionMinutes = %d", got)
	}
	realtimeLimitations, ok := realtimeCaps["limitations"].([]string)
	if !ok || !reflect.DeepEqual(realtimeLimitations, []string{
		"audio_unavailable", "host_wiring_not_implemented", "real_provider_unverified", "screen_upload_cloud",
	}) {
		t.Fatalf("realtime.limitations = %#v", realtimeCaps["limitations"])
	}

	media := mustMap(t, caps["media"], "caps.media")
	cfg := mustMap(t, media["config"], "caps.media.config")

	scale := mustMap(t, cfg["scalePercent"], "caps.media.config.scalePercent")
	if mustInt(t, scale, "min", "scalePercent") != 10 ||
		mustInt(t, scale, "max", "scalePercent") != 100 ||
		mustInt(t, scale, "step", "scalePercent") != 5 ||
		mustInt(t, scale, "default", "scalePercent") != 100 {
		t.Fatalf("unexpected scalePercent capabilities: %#v", scale)
	}

	fps := mustMap(t, cfg["maxFps"], "caps.media.config.maxFps")
	if mustInt(t, fps, "min", "maxFps") != 1 ||
		mustInt(t, fps, "max", "maxFps") != 30 ||
		mustInt(t, fps, "default", "maxFps") != 30 {
		t.Fatalf("unexpected maxFps capabilities: %#v", fps)
	}

	buf := mustMap(t, cfg["buffer"], "caps.media.config.buffer")
	bufferMinFps := mustMap(t, buf["bufferMinFps"], "buffer.bufferMinFps")
	maxImages := mustMap(t, buf["maxBufferImages"], "buffer.maxBufferImages")
	maxBytes := mustMap(t, buf["maxBufferBytes"], "buffer.maxBufferBytes")
	maxAge := mustMap(t, buf["maxFrameAgeMs"], "buffer.maxFrameAgeMs")
	historyWindow := mustMap(t, buf["historyWindowMs"], "buffer.historyWindowMs")
	if mustInt(t, bufferMinFps, "default", "buffer.bufferMinFps") != rtmedia.DefaultBufferMinFps ||
		mustInt(t, maxImages, "default", "buffer.maxBufferImages") != rtmedia.DefaultMaxBufferImages ||
		mustInt(t, maxBytes, "default", "buffer.maxBufferBytes") != rtmedia.DefaultMaxBufferBytes ||
		mustInt(t, maxAge, "default", "buffer.maxFrameAgeMs") != rtmedia.DefaultMaxFrameAgeMs {
		t.Fatalf("buffer capability defaults do not match rtmedia defaults: %#v", buf)
	}
	if mustInt(t, bufferMinFps, "min", "buffer.bufferMinFps") != rtmedia.MinFPS ||
		mustInt(t, bufferMinFps, "max", "buffer.bufferMinFps") != rtmedia.MaxFPS {
		t.Fatalf("bufferMinFps bounds mismatch: %#v", bufferMinFps)
	}
	if mustInt(t, historyWindow, "min", "buffer.historyWindowMs") != 0 ||
		mustInt(t, historyWindow, "max", "buffer.historyWindowMs") != rtmedia.MaxHistoryWindowMs ||
		mustInt(t, historyWindow, "default", "buffer.historyWindowMs") != rtmedia.DefaultHistoryWindowMs {
		t.Fatalf("historyWindowMs capability mismatch: %#v", historyWindow)
	}

	images := mustMap(t, media["images"], "caps.media.images")
	pull := mustMap(t, images["pull"], "caps.media.images.pull")
	wantKinds := []string{"latest", "lastN", "since", "window"}
	if !reflect.DeepEqual(pull["kinds"], wantKinds) {
		t.Fatalf("pull.kinds = %#v, want %#v", pull["kinds"], wantKinds)
	}
	windowCaps := mustMap(t, pull["window"], "caps.media.images.pull.window")
	if got := mustString(t, windowCaps, "status", "pull.window"); got != "available" {
		t.Fatalf("pull.window.status = %q", got)
	}
	if got := mustString(t, windowCaps, "timeBasis", "pull.window"); got != "newest_buffered_frame_captured_at" {
		t.Fatalf("pull.window.timeBasis = %q", got)
	}
	if mustInt(t, windowCaps, "defaultWindowMs", "pull.window") != rtmedia.DefaultHistoryWindowMs ||
		mustInt(t, windowCaps, "minWindowMs", "pull.window") != rtmedia.MinHistoryWindowMs ||
		mustInt(t, windowCaps, "maxWindowMs", "pull.window") != rtmedia.MaxHistoryWindowMs ||
		mustInt(t, windowCaps, "defaultMaxFrames", "pull.window") != rtmedia.DefaultWindowFrames ||
		mustInt(t, windowCaps, "maxFrames", "pull.window") != rtmedia.MaxWindowFrames {
		t.Fatalf("pull.window bounds mismatch: %#v", windowCaps)
	}
	for _, key := range []string{"endOffsetSupported", "memoryOnly", "notForActionValidation", "zeroFrameDegradedMetadata"} {
		if enabled, ok := windowCaps[key].(bool); !ok || !enabled {
			t.Fatalf("pull.window.%s = %#v, want true", key, windowCaps[key])
		}
	}
	wantDegradedReasons := []string{
		"history_shorter_than_requested",
		"history_disabled",
		"history_empty",
		"no_frames_in_window",
		"frames_omitted_for_max_frames",
		"frames_omitted_for_max_bytes",
		"frames_omitted_for_control_budget",
		"history_stale_geometry",
		"invalid_window_request",
	}
	if !reflect.DeepEqual(windowCaps["degradedReasons"], wantDegradedReasons) {
		t.Fatalf("pull.window.degradedReasons = %#v, want %#v", windowCaps["degradedReasons"], wantDegradedReasons)
	}
	wantFormats := []string{"jpeg", "png"}
	if !reflect.DeepEqual(pull["formats"], wantFormats) {
		t.Fatalf("pull.formats = %#v, want %#v", pull["formats"], wantFormats)
	}
	if got := mustString(t, pull, "transport", "pull"); got != "direct_base64_frames" {
		t.Fatalf("pull.transport = %q", got)
	}
	if chunked, ok := pull["chunkedResourceSupported"].(bool); !ok || !chunked {
		t.Fatalf("pull.chunkedResourceSupported = %#v, want true", pull["chunkedResourceSupported"])
	}
	if got := mustString(t, pull, "chunkedResourceMethod", "pull"); got != "images.chunk" {
		t.Fatalf("pull.chunkedResourceMethod = %q", got)
	}
	if got := mustInt(t, pull, "chunkedResourceChunkBytes", "pull"); got != ImageResourceChunkBytes {
		t.Fatalf("pull.chunkedResourceChunkBytes = %d, want %d", got, ImageResourceChunkBytes)
	}
	if got := mustInt(t, pull, "maxFrameBytes", "pull"); got != MaxImageFrameBytes {
		t.Fatalf("pull.maxFrameBytes = %d, want %d", got, MaxImageFrameBytes)
	}
	if got := mustInt(t, pull, "controlMessageBudgetBytes", "pull"); got != MaxControlMessageBytes {
		t.Fatalf("pull.controlMessageBudgetBytes = %d, want %d", got, MaxControlMessageBytes)
	}
	memOnly, ok := pull["memoryOnly"].(bool)
	if !ok || !memOnly {
		t.Fatalf("pull.memoryOnly = %#v, want true", pull["memoryOnly"])
	}
	videoInput := mustMap(t, media["videoInput"], "caps.media.videoInput")
	if got := mustString(t, videoInput, "status", "videoInput"); got != "degraded" {
		t.Fatalf("videoInput.status = %q, want degraded", got)
	}
	if got := mustString(t, videoInput, "reason", "videoInput"); got != "half_duplex_host_orchestrated" {
		t.Fatalf("videoInput.reason = %q", got)
	}
	if got := mustString(t, videoInput, "orchestration", "videoInput"); got != "host" {
		t.Fatalf("videoInput.orchestration = %q", got)
	}
	if got, ok := videoInput["modes"].([]string); !ok || !reflect.DeepEqual(got, []string{"pull", "push"}) {
		t.Fatalf("videoInput.modes = %#v, want [pull push]", videoInput["modes"])
	}
	if videoInput["streamingInput"] != false || videoInput["duplex"] != false ||
		videoInput["memoryOnly"] != true || videoInput["notForActionValidation"] != true {
		t.Fatalf("videoInput booleans = %#v", videoInput)
	}
	accounting := mustMap(t, videoInput["frameTokenAccounting"], "caps.media.videoInput.frameTokenAccounting")
	if accounting["known"] != false || accounting["kind"] != "provider_defined" {
		t.Fatalf("frameTokenAccounting = %#v", accounting)
	}
	tap := mustMap(t, images["tap"], "caps.media.images.tap")
	if got := mustString(t, tap, "status", "tap"); got != "available" {
		t.Fatalf("tap.status = %q", got)
	}
	if got := mustString(t, tap, "scope", "tap"); got != "primaryMonitor" {
		t.Fatalf("tap.scope = %q", got)
	}
	if got := mustString(t, tap, "format", "tap"); got != "jpeg" {
		t.Fatalf("tap.format = %q", got)
	}
	if got := mustString(t, tap, "encoder", "tap"); got != "wic" {
		t.Fatalf("tap.encoder = %q", got)
	}
	if got := mustString(t, tap, "overlayExclusion", "tap"); got != "partial" {
		t.Fatalf("tap.overlayExclusion = %q", got)
	}
	if gate, ok := tap["overlayProtectionGate"].(bool); !ok || !gate {
		t.Fatalf("tap.overlayProtectionGate = %#v, want true", tap["overlayProtectionGate"])
	}
	if got := mustInt(t, tap, "maxImageBytes", "tap"); got != MaxImageFrameBytes {
		t.Fatalf("tap.maxImageBytes = %d", got)
	}

	observationCaps, ok := caps["observation"].(map[string]any)
	if !ok {
		t.Fatalf("observation capability = %#v, want map", caps["observation"])
	}
	textEnabled, ok := observationCaps["text"].(bool)
	if !ok || !textEnabled {
		t.Fatalf("observation.text = %#v, want true", observationCaps["text"])
	}
	if mustInt(t, observationCaps, "maxTextBytes", "observation") != MaxObservationTextBytes {
		t.Fatalf("observation.maxTextBytes = %#v, want %d", observationCaps["maxTextBytes"], MaxObservationTextBytes)
	}
	withheld, ok := observationCaps["passwordValuesWithheld"].(bool)
	if !ok || !withheld {
		t.Fatalf("observation.passwordValuesWithheld = %#v, want true", observationCaps["passwordValuesWithheld"])
	}
	for _, key := range []string{"compactElements", "compactElementActions"} {
		enabled, ok := observationCaps[key].(bool)
		if !ok || !enabled {
			t.Fatalf("observation.%s = %#v, want true", key, observationCaps[key])
		}
	}

	overlayCaps := mustMap(t, caps["overlay"], "caps.overlay")
	agentCursor := mustMap(t, overlayCaps["agentCursor"], "caps.overlay.agentCursor")
	if got := mustString(t, agentCursor, "status", "agentCursor"); got != "available" {
		t.Fatalf("agentCursor.status = %q", got)
	}
	if got := mustInt(t, agentCursor, "maxDurationMs", "agentCursor"); got != MaxAgentCursorDurationMs {
		t.Fatalf("agentCursor.maxDurationMs = %d", got)
	}
	if got := mustInt(t, agentCursor, "defaultDurationMs", "agentCursor"); got != DefaultAgentCursorDurationMs {
		t.Fatalf("agentCursor.defaultDurationMs = %d", got)
	}
	annotation := mustMap(t, overlayCaps["annotation"], "caps.overlay.annotation")
	if got := mustString(t, annotation, "status", "annotation"); got != "available" {
		t.Fatalf("annotation.status = %q", got)
	}
	if got := mustInt(t, annotation, "maxGraphics", "annotation"); got != MaxOverlayAnnotationGraphics {
		t.Fatalf("annotation.maxGraphics = %d", got)
	}
	stopChrome := mustMap(t, overlayCaps["stopChrome"], "caps.overlay.stopChrome")
	if got := mustString(t, stopChrome, "status", "stopChrome"); got != "available" {
		t.Fatalf("stopChrome.status = %q", got)
	}
	if requires, ok := stopChrome["requiresCapture"].(bool); !ok || !requires {
		t.Fatalf("stopChrome.requiresCapture = %#v, want true", stopChrome["requiresCapture"])
	}
	for _, key := range []string{"messageId", "messageRevision", "messageIdempotency"} {
		if enabled, ok := overlayCaps[key].(bool); !ok || !enabled {
			t.Fatalf("overlay.%s = %#v, want true", key, overlayCaps[key])
		}
	}
	summaryControl := mustMap(t, overlayCaps["thinkingSummaryControl"], "caps.overlay.thinkingSummaryControl")
	if got := mustString(t, summaryControl, "default", "thinkingSummaryControl"); got != "auto" {
		t.Fatalf("thinkingSummaryControl.default = %q, want auto", got)
	}
	if got, ok := summaryControl["values"].([]string); !ok || !reflect.DeepEqual(got, []string{"auto", "off"}) {
		t.Fatalf("thinkingSummaryControl.values = %#v, want [auto off]", summaryControl["values"])
	}
	if got := mustString(t, summaryControl, "scope", "thinkingSummaryControl"); got != "runtime" {
		t.Fatalf("thinkingSummaryControl.scope = %q, want runtime", got)
	}
	if persisted, ok := summaryControl["persisted"].(bool); !ok || persisted {
		t.Fatalf("thinkingSummaryControl.persisted = %#v, want false", summaryControl["persisted"])
	}
	for key, want := range map[string]int{
		"maxMessageIdChars":      64,
		"maxMessageRevision":     1000000,
		"maxIdempotencyKeyChars": 64,
		"maxTrackedMessages":     32,
	} {
		if got := mustInt(t, overlayCaps, key, "overlay"); got != want {
			t.Fatalf("overlay.%s = %d, want %d", key, got, want)
		}
	}

	agentCaps := mustMap(t, caps["agent"], "caps.agent")
	batch := mustMap(t, agentCaps["batchActions"], "caps.agent.batchActions")
	if got := mustString(t, batch, "status", "batchActions"); got != "available" {
		t.Fatalf("batchActions.status = %q", got)
	}
	if got := mustString(t, batch, "transport", "batchActions"); got != "sequential_actions_append" {
		t.Fatalf("batchActions.transport = %q", got)
	}
	if got := mustInt(t, batch, "maxBatchSteps", "batchActions"); got != MaxBatchSteps || MaxBatchSteps != 8 {
		t.Fatalf("batchActions.maxBatchSteps = %d", got)
	}
	if got := mustInt(t, batch, "maxBatchTextBytes", "batchActions"); got != MaxBatchTextBytes || MaxBatchTextBytes != 16384 {
		t.Fatalf("batchActions.maxBatchTextBytes = %d", got)
	}
	if got := mustInt(t, batch, "maxBatchWaitMs", "batchActions"); got != MaxBatchWaitMs || MaxBatchWaitMs != 60000 {
		t.Fatalf("batchActions.maxBatchWaitMs = %d", got)
	}
	if got := mustInt(t, batch, "maxBatchTimeoutMs", "batchActions"); got != MaxBatchTimeoutMs || MaxBatchTimeoutMs != 120000 {
		t.Fatalf("batchActions.maxBatchTimeoutMs = %d", got)
	}
	if got := mustString(t, batch, "timeoutScope", "batchActions"); got != "step_boundaries" {
		t.Fatalf("batchActions.timeoutScope = %q", got)
	}
	for _, key := range []string{"sharedSnapshotRequired", "failFast", "perStepConsent", "partialNoRollback"} {
		if enabled, ok := batch[key].(bool); !ok || !enabled {
			t.Fatalf("batchActions.%s = %#v, want true", key, batch[key])
		}
	}

	uiCaps := mustMap(t, caps["ui"], "caps.ui")
	if closed, ok := uiCaps["requestClosed"].(bool); !ok || !closed {
		t.Fatalf("ui.requestClosed = %#v, want true", uiCaps["requestClosed"])
	}

	limitations, ok := caps["limitations"].([]map[string]any)
	if !ok || len(limitations) == 0 {
		t.Fatalf("limitations = %#v, want non-empty []map[string]any", caps["limitations"])
	}
	foundImageTap := false
	foundChunked := false
	foundOverlay := false
	foundMediaConfigure := false
	for i, lim := range limitations {
		code := mustString(t, lim, "code", "limitations")
		if code == "" || mustString(t, lim, "severity", "limitations") == "" || mustString(t, lim, "message", "limitations") == "" {
			t.Fatalf("limitations[%d] has empty field: %#v", i, lim)
		}
		switch code {
		case "image_tap_not_wired":
			foundImageTap = true
		case "chunked_resource_not_wired":
			foundChunked = true
		case "overlay_exclusion_unverified":
			foundOverlay = true
		case "media_configure_not_applied_to_helper":
			foundMediaConfigure = true
		}
	}
	if foundImageTap {
		t.Fatal("limitations still report image_tap_not_wired after image tap wiring")
	}
	if foundChunked {
		t.Fatal("limitations still report chunked_resource_not_wired after chunked resource transport")
	}
	if foundMediaConfigure {
		t.Fatal("limitations still report media_configure_not_applied_to_helper after helper reconfiguration wiring")
	}
	if !foundOverlay {
		t.Fatal("limitations missing overlay_exclusion_unverified")
	}

	// JSON marshaling must be deterministic and only contain primitive values.
	b1, err := json.Marshal(caps)
	if err != nil {
		t.Fatalf("marshal capabilities: %v", err)
	}
	b2, err := json.Marshal(ExtensionCapabilities())
	if err != nil {
		t.Fatalf("marshal capabilities again: %v", err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("capability JSON is not deterministic:\n%s\n%s", b1, b2)
	}

	// Mutating one returned document must not affect a fresh call.
	limitations[0]["code"] = "mutated"
	cfg["maxFps"].(map[string]any)["default"] = 999
	fresh := ExtensionCapabilities()
	freshMedia := mustMap(t, fresh["media"], "fresh.media")
	freshCfg := mustMap(t, freshMedia["config"], "fresh.media.config")
	if got := mustInt(t, mustMap(t, freshCfg["maxFps"], "fresh.maxFps"), "default", "fresh.maxFps"); got != 30 {
		t.Fatalf("shared capability state leaked, maxFps default = %d", got)
	}
	freshLimitations := fresh["limitations"].([]map[string]any)
	if got := mustString(t, freshLimitations[0], "code", "fresh.limitations[0]"); got != "overlay_exclusion_unverified" {
		t.Fatalf("shared limitations state leaked, code = %q", got)
	}
	if got := mustString(t, freshLimitations[1], "code", "fresh.limitations[1]"); got != "desktop_shell_uwp_best_effort" {
		t.Fatalf("limitations[1] = %q, want desktop_shell_uwp_best_effort", got)
	}
}

func TestDecodeMediaConfigureParamsStrict(t *testing.T) {
	// Valid empty object yields all-omitted params.
	p, err := DecodeMediaConfigureParams([]byte(`{}`))
	if err != nil {
		t.Fatalf("decode {}: %v", err)
	}
	if p.ScalePercent != nil || p.MaxFps != nil || p.Buffer != nil {
		t.Fatalf("decode {} = %#v, want all nil", p)
	}

	// Valid full object.
	p, err = DecodeMediaConfigureParams([]byte(`{
		"scalePercent": 50,
		"maxFps": 10,
		"buffer": {
			"bufferMinFps": 5,
			"maxBufferImages": 6,
			"maxBufferBytes": 1048576,
			"maxFrameAgeMs": 0,
			"historyWindowMs": 12000
		}
	}`))
	if err != nil {
		t.Fatalf("decode full object: %v", err)
	}
	if p.ScalePercent == nil || *p.ScalePercent != 50 ||
		p.MaxFps == nil || *p.MaxFps != 10 ||
		p.Buffer == nil ||
		p.Buffer.BufferMinFps == nil || *p.Buffer.BufferMinFps != 5 ||
		p.Buffer.MaxBufferImages == nil || *p.Buffer.MaxBufferImages != 6 ||
		p.Buffer.MaxBufferBytes == nil || *p.Buffer.MaxBufferBytes != 1048576 ||
		p.Buffer.MaxFrameAgeMs == nil || *p.Buffer.MaxFrameAgeMs != 0 ||
		p.Buffer.HistoryWindowMs == nil || *p.Buffer.HistoryWindowMs != 12000 {
		t.Fatalf("unexpected decoded params: %#v", p)
	}

	// Explicit zero is preserved and distinguished from omitted.
	p, err = DecodeMediaConfigureParams([]byte(`{"buffer":{"maxFrameAgeMs":0}}`))
	if err != nil {
		t.Fatalf("decode zero buffer field: %v", err)
	}
	if p.Buffer == nil || p.Buffer.MaxFrameAgeMs == nil || *p.Buffer.MaxFrameAgeMs != 0 {
		t.Fatalf("explicit zero was not preserved: %#v", p)
	}
	if p.Buffer.BufferMinFps != nil || p.Buffer.MaxBufferImages != nil || p.Buffer.MaxBufferBytes != nil {
		t.Fatalf("omitted buffer fields should stay nil: %#v", p.Buffer)
	}

	// Empty buffer object is valid and preserves all base buffer values.
	p, err = DecodeMediaConfigureParams([]byte(`{"buffer":{}}`))
	if err != nil {
		t.Fatalf("decode empty buffer: %v", err)
	}
	if p.Buffer == nil {
		t.Fatal("empty buffer object should produce non-nil Buffer")
	}

	invalid := []struct {
		name string
		in   []byte
	}{
		{"empty", []byte(``)},
		{"whitespace", []byte(" \r\n\t")},
		{"null", []byte(`null`)},
		{"array", []byte(`[]`)},
		{"string", []byte(`"x"`)},
		{"bool", []byte(`true`)},
		{"number", []byte(`42`)},
		{"unknown top-level field", []byte(`{"foo":1}`)},
		{"wrong case field", []byte(`{"ScalePercent":50}`)},
		{"unknown nested field", []byte(`{"buffer":{"foo":1}}`)},
		{"wrong case nested field", []byte(`{"buffer":{"BufferMinFps":5}}`)},
		{"trailing object", []byte(`{"scalePercent":50} {}`)},
		{"trailing number", []byte(`{"scalePercent":50} 17`)},
		{"trailing garbage", []byte(`{"scalePercent":50}x`)},
		{"fraction scalePercent", []byte(`{"scalePercent":50.5}`)},
		{"decimal scalePercent", []byte(`{"scalePercent":50.0}`)},
		{"exponent scalePercent", []byte(`{"scalePercent":1e2}`)},
		{"string scalePercent", []byte(`{"scalePercent":"50"}`)},
		{"bool scalePercent", []byte(`{"scalePercent":true}`)},
		{"null scalePercent", []byte(`{"scalePercent":null}`)},
		{"overflow scalePercent", []byte(`{"scalePercent":999999999999999999999999}`)},
		{"fraction maxFps", []byte(`{"maxFps":10.5}`)},
		{"exponent maxFps", []byte(`{"maxFps":1e1}`)},
		{"buffer null", []byte(`{"buffer":null}`)},
		{"buffer array", []byte(`{"buffer":[]}`)},
		{"buffer number", []byte(`{"buffer":5}`)},
		{"buffer string", []byte(`{"buffer":"x"}`)},
		{"fraction bufferMinFps", []byte(`{"buffer":{"bufferMinFps":5.5}}`)},
		{"decimal maxBufferImages", []byte(`{"buffer":{"maxBufferImages":2.0}}`)},
		{"string maxBufferBytes", []byte(`{"buffer":{"maxBufferBytes":"10"}}`)},
		{"exponent maxFrameAgeMs", []byte(`{"buffer":{"maxFrameAgeMs":2e3}}`)},
		{"fraction historyWindowMs", []byte(`{"buffer":{"historyWindowMs":5000.5}}`)},
		{"decimal historyWindowMs", []byte(`{"buffer":{"historyWindowMs":5000.0}}`)},
		{"string historyWindowMs", []byte(`{"buffer":{"historyWindowMs":"5000"}}`)},
		{"duplicate top-level", []byte(`{"scalePercent":50,"scalePercent":60}`)},
		{"duplicate nested", []byte(`{"buffer":{"maxBufferImages":2,"maxBufferImages":3}}`)},
		{"invalid utf8", []byte{'{', '"', 0xff, '"', ':', '1', '}'}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeMediaConfigureParams(tc.in)
			if err == nil {
				t.Fatalf("DecodeMediaConfigureParams(%q) succeeded with %#v, want error", tc.in, got)
			}
			if code := ErrorCode(err); code != CodeInvalidParams {
				t.Fatalf("error code = %q, want %q (err=%v)", code, CodeInvalidParams, err)
			}
			if !reflect.DeepEqual(got, MediaConfigureParams{}) {
				t.Fatalf("decoded value on error = %#v, want zero", got)
			}
		})
	}

	// Decode is schema-only; out-of-range but integer values are rejected by Apply.
	p, err = DecodeMediaConfigureParams([]byte(`{"scalePercent":52,"maxFps":31}`))
	if err != nil {
		t.Fatalf("schema-valid out-of-range params should decode: %v", err)
	}
	if _, err := p.Apply(rtmedia.DefaultConfig()); err == nil {
		t.Fatal("Apply accepted out-of-range values")
	}
}

func TestMediaConfigureApplyAndEffective(t *testing.T) {
	defaultCfg := rtmedia.DefaultConfig()

	// Zero params preserve the base defaults.
	cfg, err := (MediaConfigureParams{}).Apply(defaultCfg)
	if err != nil {
		t.Fatalf("Apply zero params: %v", err)
	}
	if cfg != defaultCfg {
		t.Fatalf("Apply zero params = %#v, want %#v", cfg, defaultCfg)
	}

	// 50% scaling example: 1920x1200 -> 960x600, other fields stay default.
	p, err := DecodeMediaConfigureParams([]byte(`{"scalePercent":50}`))
	if err != nil {
		t.Fatalf("decode scalePercent=50: %v", err)
	}
	cfg, err = p.Apply(defaultCfg)
	if err != nil {
		t.Fatalf("apply scalePercent=50: %v", err)
	}
	if cfg.ScalePercent != 50 || cfg.MaxFps != defaultCfg.MaxFps || cfg.Buffer != defaultCfg.Buffer {
		t.Fatalf("partial apply = %#v", cfg)
	}
	w, h := cfg.ScaledDimensions(1920, 1200)
	if w != 960 || h != 600 {
		t.Fatalf("ScaledDimensions(1920,1200) = %dx%d, want 960x600", w, h)
	}
	if w, h := rtmedia.ScaleDimensions(1920, 1200, 50); w != 960 || h != 600 {
		t.Fatalf("rtmedia.ScaleDimensions(1920,1200,50) = %dx%d, want 960x600", w, h)
	}

	eff, err := p.Effective(defaultCfg)
	if err != nil {
		t.Fatalf("Effective(50%%): %v", err)
	}
	requested := mustMap(t, eff["requested"], "effective.requested")
	if len(requested) != 1 || mustInt(t, requested, "scalePercent", "requested") != 50 {
		t.Fatalf("unexpected requested map: %#v", requested)
	}
	if _, exists := requested["maxFps"]; exists {
		t.Fatalf("requested should not invent omitted fields: %#v", requested)
	}
	effective := mustMap(t, eff["effective"], "effective.effective")
	if mustInt(t, effective, "scalePercent", "effective") != 50 ||
		mustInt(t, effective, "maxFps", "effective") != 30 {
		t.Fatalf("unexpected effective map: %#v", effective)
	}
	effBuffer := mustMap(t, effective["buffer"], "effective.buffer")
	if mustInt(t, effBuffer, "bufferMinFps", "effective.buffer") != rtmedia.DefaultBufferMinFps ||
		mustInt(t, effBuffer, "maxBufferImages", "effective.buffer") != rtmedia.DefaultMaxBufferImages ||
		mustInt(t, effBuffer, "maxBufferBytes", "effective.buffer") != rtmedia.DefaultMaxBufferBytes ||
		mustInt(t, effBuffer, "maxFrameAgeMs", "effective.buffer") != rtmedia.DefaultMaxFrameAgeMs ||
		mustInt(t, effBuffer, "historyWindowMs", "effective.buffer") != rtmedia.DefaultHistoryWindowMs {
		t.Fatalf("unexpected effective buffer: %#v", effBuffer)
	}
	defaults := mustMap(t, eff["defaults"], "effective.defaults")
	if mustInt(t, defaults, "scalePercent", "defaults") != 100 ||
		mustInt(t, defaults, "maxFps", "defaults") != 30 {
		t.Fatalf("unexpected defaults map: %#v", defaults)
	}
	if _, err := json.Marshal(eff); err != nil {
		t.Fatalf("marshal Effective output: %v", err)
	}

	// Partial update preserves untouched custom base values.
	customBase := rtmedia.Config{
		ScalePercent: 75,
		MaxFps:       20,
		Buffer: rtmedia.BufferConfig{
			BufferMinFps:    6,
			MaxBufferImages: 4,
			MaxBufferBytes:  1 << 20,
			MaxFrameAgeMs:   500,
			HistoryWindowMs: 12000,
		},
	}
	p, err = DecodeMediaConfigureParams([]byte(`{"maxFps":10,"buffer":{"maxBufferImages":2}}`))
	if err != nil {
		t.Fatalf("decode partial custom: %v", err)
	}
	cfg, err = p.Apply(customBase)
	if err != nil {
		t.Fatalf("apply partial custom: %v", err)
	}
	wantCustom := rtmedia.Config{
		ScalePercent: 75,
		MaxFps:       10,
		Buffer: rtmedia.BufferConfig{
			BufferMinFps:    6,
			MaxBufferImages: 2,
			MaxBufferBytes:  1 << 20,
			MaxFrameAgeMs:   500,
			HistoryWindowMs: 12000,
		},
	}
	if cfg != wantCustom {
		t.Fatalf("partial custom apply = %#v, want %#v", cfg, wantCustom)
	}
	eff, err = p.Effective(customBase)
	if err != nil {
		t.Fatalf("Effective custom: %v", err)
	}
	requested = mustMap(t, eff["requested"], "custom.requested")
	reqBuf := mustMap(t, requested["buffer"], "custom.requested.buffer")
	if mustInt(t, requested, "maxFps", "custom.requested") != 10 ||
		mustInt(t, reqBuf, "maxBufferImages", "custom.requested.buffer") != 2 ||
		len(reqBuf) != 1 {
		t.Fatalf("unexpected custom requested map: %#v", requested)
	}
	effective = mustMap(t, eff["effective"], "custom.effective")
	if mustInt(t, effective, "scalePercent", "custom.effective") != 75 {
		t.Fatalf("custom effective lost base scalePercent: %#v", effective)
	}

	// bufferMinFps > maxFps conflict is rejected, not clamped.
	conflictCases := []string{
		`{"maxFps":3}`,
		`{"maxFps":5,"buffer":{"bufferMinFps":10}}`,
		`{"buffer":{"bufferMinFps":10}}`,
	}
	for _, raw := range conflictCases {
		p, err := DecodeMediaConfigureParams([]byte(raw))
		if err != nil {
			t.Fatalf("decode conflict case %s: %v", raw, err)
		}
		// For the third case base must be reduced so the conflict is explicit.
		base := defaultCfg
		if raw == `{"buffer":{"bufferMinFps":10}}` {
			base.MaxFps = 8
		}
		got, err := p.Apply(base)
		if err == nil {
			t.Fatalf("Apply(%s) succeeded with %#v, want conflict", raw, got)
		}
		if !errors.Is(err, &rtmedia.Error{Code: rtmedia.CodeConfigConflict}) {
			t.Fatalf("Apply(%s) err = %v, want CodeConfigConflict", raw, err)
		}
		if rtmedia.ErrorCode(err) != rtmedia.CodeConfigConflict {
			t.Fatalf("Apply(%s) code = %q", raw, rtmedia.ErrorCode(err))
		}
		if got != (rtmedia.Config{}) {
			t.Fatalf("Apply(%s) returned non-zero config on error: %#v", raw, got)
		}
	}

	// Field-level validation is delegated to rtmedia.
	invalid := []struct {
		raw  string
		code string
	}{
		{`{"scalePercent":5}`, rtmedia.CodeInvalidScalePercent},
		{`{"scalePercent":52}`, rtmedia.CodeInvalidScalePercent},
		{`{"scalePercent":105}`, rtmedia.CodeInvalidScalePercent},
		{`{"maxFps":0}`, rtmedia.CodeInvalidMaxFps},
		{`{"maxFps":31}`, rtmedia.CodeInvalidMaxFps},
		{`{"buffer":{"bufferMinFps":0}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"bufferMinFps":31}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"maxBufferImages":0}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"maxBufferBytes":0}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"maxFrameAgeMs":-1}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"historyWindowMs":-1}}`, rtmedia.CodeInvalidBufferConfig},
		{`{"buffer":{"historyWindowMs":30001}}`, rtmedia.CodeInvalidBufferConfig},
	}
	for _, tc := range invalid {
		p, err := DecodeMediaConfigureParams([]byte(tc.raw))
		if err != nil {
			t.Fatalf("decode %s: %v", tc.raw, err)
		}
		if _, err := p.Apply(defaultCfg); err == nil {
			t.Fatalf("Apply(%s) succeeded, want %s", tc.raw, tc.code)
		} else if got := rtmedia.ErrorCode(err); got != tc.code {
			t.Fatalf("Apply(%s) code = %q, want %q (err=%v)", tc.raw, got, tc.code, err)
		}
		if eff, err := p.Effective(defaultCfg); err == nil || eff != nil {
			t.Fatalf("Effective(%s) = (%#v, %v), want (nil, error)", tc.raw, eff, err)
		}
	}
}

func TestMediaConfigureHistoryWindowMs(t *testing.T) {
	defaultCfg := rtmedia.DefaultConfig()

	// Decode and apply a partial historyWindowMs update.
	p, err := DecodeMediaConfigureParams([]byte(`{"buffer":{"historyWindowMs":5000}}`))
	if err != nil {
		t.Fatalf("decode historyWindowMs=5000: %v", err)
	}
	if p.Buffer == nil || p.Buffer.HistoryWindowMs == nil || *p.Buffer.HistoryWindowMs != 5000 {
		t.Fatalf("decoded historyWindowMs = %#v", p)
	}
	if p.Buffer.BufferMinFps != nil || p.Buffer.MaxBufferImages != nil ||
		p.Buffer.MaxBufferBytes != nil || p.Buffer.MaxFrameAgeMs != nil {
		t.Fatalf("omitted buffer fields should stay nil: %#v", p.Buffer)
	}
	cfg, err := p.Apply(defaultCfg)
	if err != nil {
		t.Fatalf("Apply historyWindowMs=5000: %v", err)
	}
	if cfg.Buffer.HistoryWindowMs != 5000 {
		t.Fatalf("applied historyWindowMs = %d, want 5000", cfg.Buffer.HistoryWindowMs)
	}
	if cfg.Buffer.BufferMinFps != defaultCfg.Buffer.BufferMinFps ||
		cfg.Buffer.MaxBufferImages != defaultCfg.Buffer.MaxBufferImages ||
		cfg.Buffer.MaxBufferBytes != defaultCfg.Buffer.MaxBufferBytes ||
		cfg.Buffer.MaxFrameAgeMs != defaultCfg.Buffer.MaxFrameAgeMs {
		t.Fatalf("partial historyWindowMs apply changed other buffer fields: %#v", cfg.Buffer)
	}
	eff, err := p.Effective(defaultCfg)
	if err != nil {
		t.Fatalf("Effective historyWindowMs=5000: %v", err)
	}
	requested := mustMap(t, eff["requested"], "requested")
	reqBuf := mustMap(t, requested["buffer"], "requested.buffer")
	if len(reqBuf) != 1 || mustInt(t, reqBuf, "historyWindowMs", "requested.buffer") != 5000 {
		t.Fatalf("unexpected requested map: %#v", eff["requested"])
	}
	effective := mustMap(t, eff["effective"], "effective")
	effBuf := mustMap(t, effective["buffer"], "effective.buffer")
	if mustInt(t, effBuf, "historyWindowMs", "effective.buffer") != 5000 {
		t.Fatalf("effective historyWindowMs mismatch: %#v", effBuf)
	}
	defaults := mustMap(t, eff["defaults"], "defaults")
	defBuf := mustMap(t, defaults["buffer"], "defaults.buffer")
	if mustInt(t, defBuf, "historyWindowMs", "defaults.buffer") != rtmedia.DefaultHistoryWindowMs {
		t.Fatalf("defaults historyWindowMs mismatch: %#v", defBuf)
	}

	// Explicit zero is preserved and disables window history.
	p, err = DecodeMediaConfigureParams([]byte(`{"buffer":{"historyWindowMs":0}}`))
	if err != nil {
		t.Fatalf("decode historyWindowMs=0: %v", err)
	}
	if p.Buffer == nil || p.Buffer.HistoryWindowMs == nil || *p.Buffer.HistoryWindowMs != 0 {
		t.Fatalf("explicit zero historyWindowMs not preserved: %#v", p)
	}
	cfg, err = p.Apply(defaultCfg)
	if err != nil {
		t.Fatalf("Apply historyWindowMs=0: %v", err)
	}
	if cfg.Buffer.HistoryWindowMs != 0 {
		t.Fatalf("applied historyWindowMs = %d, want 0", cfg.Buffer.HistoryWindowMs)
	}

	// Bounds are validated by rtmedia on Apply/Effective.
	for _, raw := range []string{
		`{"buffer":{"historyWindowMs":-1}}`,
		`{"buffer":{"historyWindowMs":30001}}`,
		`{"buffer":{"historyWindowMs":99}}`,
	} {
		p, err := DecodeMediaConfigureParams([]byte(raw))
		if err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		if _, err := p.Apply(defaultCfg); rtmedia.ErrorCode(err) != rtmedia.CodeInvalidBufferConfig {
			t.Fatalf("Apply(%s) error = %v, want %s", raw, err, rtmedia.CodeInvalidBufferConfig)
		}
		if eff, err := p.Effective(defaultCfg); err == nil || eff != nil {
			t.Fatalf("Effective(%s) = (%#v, %v), want (nil, error)", raw, eff, err)
		}
	}
}

func TestDecodeImagePullParams(t *testing.T) {
	valid := []struct {
		name    string
		raw     string
		want    ImagePullParams
		wantReq rtmedia.PullRequest
	}{
		{
			name:    "latest",
			raw:     `{"kind":"latest"}`,
			want:    ImagePullParams{Kind: "latest"},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindLatest},
		},
		{
			name:    "latest maxBytes",
			raw:     `{"kind":"latest","maxBytes":4096}`,
			want:    ImagePullParams{Kind: "latest", MaxBytes: 4096},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindLatest, MaxBytes: 4096},
		},
		{
			name:    "latest explicit zeros",
			raw:     `{"kind":"latest","count":0,"sinceFrameId":0,"maxBytes":0}`,
			want:    ImagePullParams{Kind: "latest"},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindLatest},
		},
		{
			name:    "lastN",
			raw:     `{"kind":"lastN","count":3}`,
			want:    ImagePullParams{Kind: "lastN", Count: 3},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 3},
		},
		{
			name:    "lastN maxBytes",
			raw:     `{"kind":"lastN","count":3,"maxBytes":1024}`,
			want:    ImagePullParams{Kind: "lastN", Count: 3, MaxBytes: 1024},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindLastN, Count: 3, MaxBytes: 1024},
		},
		{
			name:    "since maps count to max",
			raw:     `{"kind":"since","sinceFrameId":42,"count":5}`,
			want:    ImagePullParams{Kind: "since", SinceFrameID: 42, Count: 5},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 42, Max: 5},
		},
		{
			name:    "since zero frame id and maxBytes",
			raw:     `{"kind":"since","sinceFrameId":0,"count":1,"maxBytes":10}`,
			want:    ImagePullParams{Kind: "since", SinceFrameID: 0, Count: 1, MaxBytes: 10},
			wantReq: rtmedia.PullRequest{Kind: rtmedia.PullKindSince, SinceFrameID: 0, Max: 1, MaxBytes: 10},
		},
		{
			name: "window defaults",
			raw:  `{"kind":"window"}`,
			want: ImagePullParams{Kind: "window"},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  rtmedia.DefaultHistoryWindowMs,
				MaxFrames: rtmedia.DefaultWindowFrames,
			},
		},
		{
			name: "window explicit zeros normalize to defaults",
			raw:  `{"kind":"window","windowMs":0,"endMs":0,"maxFrames":0,"maxBytes":0}`,
			want: ImagePullParams{Kind: "window"},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  rtmedia.DefaultHistoryWindowMs,
				MaxFrames: rtmedia.DefaultWindowFrames,
			},
		},
		{
			name: "window explicit fields",
			raw:  `{"kind":"window","windowMs":5000,"endMs":1000,"maxFrames":4,"maxBytes":4096}`,
			want: ImagePullParams{Kind: "window", WindowMs: 5000, EndMs: 1000, MaxFrames: 4, MaxBytes: 4096},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  5000,
				EndMs:     1000,
				MaxFrames: 4,
				MaxBytes:  4096,
			},
		},
		{
			name: "window end offset with default maxFrames",
			raw:  `{"kind":"window","windowMs":1000,"endMs":500}`,
			want: ImagePullParams{Kind: "window", WindowMs: 1000, EndMs: 500},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  1000,
				EndMs:     500,
				MaxFrames: rtmedia.DefaultWindowFrames,
			},
		},
		{
			name: "window min bounds",
			raw:  `{"kind":"window","windowMs":100,"maxFrames":1}`,
			want: ImagePullParams{Kind: "window", WindowMs: 100, MaxFrames: 1},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  100,
				MaxFrames: 1,
			},
		},
		{
			name: "window max bounds",
			raw:  `{"kind":"window","windowMs":30000,"endMs":29999,"maxFrames":16}`,
			want: ImagePullParams{Kind: "window", WindowMs: 30000, EndMs: 29999, MaxFrames: 16},
			wantReq: rtmedia.PullRequest{
				Kind:      rtmedia.PullKindWindow,
				WindowMs:  30000,
				EndMs:     29999,
				MaxFrames: 16,
			},
		},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeImagePullParams([]byte(tc.raw))
			if err != nil {
				t.Fatalf("decode %s: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("decoded = %#v, want %#v", got, tc.want)
			}
			req, err := got.ToPullRequest()
			if err != nil {
				t.Fatalf("ToPullRequest: %v", err)
			}
			if req != tc.wantReq {
				t.Fatalf("PullRequest = %#v, want %#v", req, tc.wantReq)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
		})
	}

	invalid := []struct {
		name     string
		raw      []byte
		wantCode string
	}{
		{"empty", []byte(``), CodeInvalidParams},
		{"whitespace", []byte(" \n"), CodeInvalidParams},
		{"null", []byte(`null`), CodeInvalidParams},
		{"array", []byte(`[]`), CodeInvalidParams},
		{"string", []byte(`"latest"`), CodeInvalidParams},
		{"kind not string", []byte(`{"kind":5}`), CodeInvalidParams},
		{"unknown field", []byte(`{"kind":"latest","foo":1}`), CodeInvalidParams},
		{"max field rejected", []byte(`{"kind":"latest","max":1}`), CodeInvalidParams},
		{"wrong case kind", []byte(`{"Kind":"latest"}`), CodeInvalidParams},
		{"trailing json", []byte(`{"kind":"latest"} {}`), CodeInvalidParams},
		{"trailing garbage", []byte(`{"kind":"latest"}x`), CodeInvalidParams},
		{"count decimal", []byte(`{"kind":"lastN","count":2.0}`), CodeInvalidParams},
		{"count exponent", []byte(`{"kind":"lastN","count":1e0}`), CodeInvalidParams},
		{"count string", []byte(`{"kind":"lastN","count":"2"}`), CodeInvalidParams},
		{"count null", []byte(`{"kind":"lastN","count":null}`), CodeInvalidParams},
		{"sinceFrameId negative", []byte(`{"kind":"since","sinceFrameId":-1,"count":1}`), CodeInvalidParams},
		{"sinceFrameId decimal", []byte(`{"kind":"since","sinceFrameId":1.5,"count":1}`), CodeInvalidParams},
		{"sinceFrameId string", []byte(`{"kind":"since","sinceFrameId":"1","count":1}`), CodeInvalidParams},
		{"maxBytes decimal", []byte(`{"kind":"latest","maxBytes":1.5}`), CodeInvalidParams},
		{"maxBytes string", []byte(`{"kind":"latest","maxBytes":"10"}`), CodeInvalidParams},
		{"duplicate kind", []byte(`{"kind":"latest","kind":"latest"}`), CodeInvalidParams},
		{"invalid utf8", []byte{'{', '"', 'k', '"', ':', '"', 0xff, '"', '}'}, CodeInvalidParams},
		{"missing kind", []byte(`{}`), rtmedia.CodeInvalidPullRequest},
		{"unknown kind", []byte(`{"kind":"all"}`), rtmedia.CodeInvalidPullRequest},
		{"latest with count", []byte(`{"kind":"latest","count":1}`), rtmedia.CodeInvalidPullRequest},
		{"latest with sinceFrameId", []byte(`{"kind":"latest","sinceFrameId":1}`), rtmedia.CodeInvalidPullRequest},
		{"latest negative maxBytes", []byte(`{"kind":"latest","maxBytes":-1}`), rtmedia.CodeInvalidPullRequest},
		{"lastN missing count", []byte(`{"kind":"lastN"}`), rtmedia.CodeInvalidPullRequest},
		{"lastN zero count", []byte(`{"kind":"lastN","count":0}`), rtmedia.CodeInvalidPullRequest},
		{"lastN negative count", []byte(`{"kind":"lastN","count":-2}`), rtmedia.CodeInvalidPullRequest},
		{"lastN with sinceFrameId", []byte(`{"kind":"lastN","count":2,"sinceFrameId":1}`), rtmedia.CodeInvalidPullRequest},
		{"lastN negative maxBytes", []byte(`{"kind":"lastN","count":2,"maxBytes":-1}`), rtmedia.CodeInvalidPullRequest},
		{"since missing count", []byte(`{"kind":"since","sinceFrameId":1}`), rtmedia.CodeInvalidPullRequest},
		{"since zero count", []byte(`{"kind":"since","sinceFrameId":1,"count":0}`), rtmedia.CodeInvalidPullRequest},
		{"since negative count", []byte(`{"kind":"since","sinceFrameId":1,"count":-1}`), rtmedia.CodeInvalidPullRequest},
		{"since negative maxBytes", []byte(`{"kind":"since","sinceFrameId":1,"count":1,"maxBytes":-1}`), rtmedia.CodeInvalidPullRequest},
		{"windowMs decimal", []byte(`{"kind":"window","windowMs":1000.0}`), CodeInvalidParams},
		{"windowMs exponent", []byte(`{"kind":"window","windowMs":1e3}`), CodeInvalidParams},
		{"windowMs string", []byte(`{"kind":"window","windowMs":"1000"}`), CodeInvalidParams},
		{"endMs decimal", []byte(`{"kind":"window","endMs":1.5}`), CodeInvalidParams},
		{"maxFrames string", []byte(`{"kind":"window","maxFrames":"4"}`), CodeInvalidParams},
		{"window max field rejected", []byte(`{"kind":"window","max":1}`), CodeInvalidParams},
		{"window mixed count", []byte(`{"kind":"window","count":1}`), rtmedia.CodeInvalidPullRequest},
		{"window mixed sinceFrameId", []byte(`{"kind":"window","sinceFrameId":1}`), rtmedia.CodeInvalidPullRequest},
		{"window windowMs below min", []byte(`{"kind":"window","windowMs":99}`), rtmedia.CodeInvalidPullRequest},
		{"window windowMs above max", []byte(`{"kind":"window","windowMs":30001}`), rtmedia.CodeInvalidPullRequest},
		{"window windowMs negative", []byte(`{"kind":"window","windowMs":-1}`), rtmedia.CodeInvalidPullRequest},
		{"window endMs negative", []byte(`{"kind":"window","endMs":-1}`), rtmedia.CodeInvalidPullRequest},
		{"window endMs equals default windowMs", []byte(`{"kind":"window","endMs":30000}`), rtmedia.CodeInvalidPullRequest},
		{"window endMs equals windowMs", []byte(`{"kind":"window","windowMs":1000,"endMs":1000}`), rtmedia.CodeInvalidPullRequest},
		{"window endMs above windowMs", []byte(`{"kind":"window","windowMs":1000,"endMs":1500}`), rtmedia.CodeInvalidPullRequest},
		{"window maxFrames negative", []byte(`{"kind":"window","maxFrames":-1}`), rtmedia.CodeInvalidPullRequest},
		{"window maxFrames above max", []byte(`{"kind":"window","maxFrames":17}`), rtmedia.CodeInvalidPullRequest},
		{"window negative maxBytes", []byte(`{"kind":"window","maxBytes":-1}`), rtmedia.CodeInvalidPullRequest},
		{"latest with windowMs", []byte(`{"kind":"latest","windowMs":1000}`), rtmedia.CodeInvalidPullRequest},
		{"latest with endMs", []byte(`{"kind":"latest","endMs":1}`), rtmedia.CodeInvalidPullRequest},
		{"latest with maxFrames", []byte(`{"kind":"latest","maxFrames":2}`), rtmedia.CodeInvalidPullRequest},
		{"lastN with windowMs", []byte(`{"kind":"lastN","count":2,"windowMs":1000}`), rtmedia.CodeInvalidPullRequest},
		{"lastN with endMs", []byte(`{"kind":"lastN","count":2,"endMs":1}`), rtmedia.CodeInvalidPullRequest},
		{"lastN with maxFrames", []byte(`{"kind":"lastN","count":2,"maxFrames":2}`), rtmedia.CodeInvalidPullRequest},
		{"since with windowMs", []byte(`{"kind":"since","sinceFrameId":1,"count":1,"windowMs":1000}`), rtmedia.CodeInvalidPullRequest},
		{"since with endMs", []byte(`{"kind":"since","sinceFrameId":1,"count":1,"endMs":1}`), rtmedia.CodeInvalidPullRequest},
		{"since with maxFrames", []byte(`{"kind":"since","sinceFrameId":1,"count":1,"maxFrames":2}`), rtmedia.CodeInvalidPullRequest},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeImagePullParams(tc.raw)
			if err == nil {
				t.Fatalf("DecodeImagePullParams(%q) succeeded with %#v, want error", tc.raw, got)
			}
			code := ErrorCode(err)
			if code == "" {
				code = rtmedia.ErrorCode(err)
			}
			if code != tc.wantCode {
				t.Fatalf("error code = %q, want %q (err=%v)", code, tc.wantCode, err)
			}
			if got != (ImagePullParams{}) {
				t.Fatalf("decoded value on error = %#v, want zero", got)
			}
		})
	}

	// Manually constructed params validate through ToPullRequest as well.
	if _, err := (ImagePullParams{Kind: "since", SinceFrameID: 1}).ToPullRequest(); err == nil {
		t.Fatal("since without count should fail ToPullRequest")
	} else if rtmedia.ErrorCode(err) != rtmedia.CodeInvalidPullRequest {
		t.Fatalf("ToPullRequest error code = %q", rtmedia.ErrorCode(err))
	}
}

func testFrame(frameID uint64, data []byte) rtmedia.EncodedImage {
	return rtmedia.EncodedImage{
		FrameMeta: rtmedia.FrameMeta{
			FrameID:          frameID,
			PtsUs:            int64(frameID) * 33333,
			CapturedAtUs:     int64(frameID) * 1000,
			GeometryRevision: 3,
			SourceWidth:      1920,
			SourceHeight:     1200,
			ImageWidth:       960,
			ImageHeight:      600,
			ScalePercent:     50,
			Format:           rtmedia.FormatJPEG,
			ByteSize:         len(data),
			Key:              frameID == 7,
			Quality:          85,
		},
		Data: data,
	}
}

func TestPlanImageTransfer(t *testing.T) {
	data1 := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9} // 10 bytes
	data2 := []byte("abcdefg")                    // 7 bytes
	frames := []rtmedia.EncodedImage{
		testFrame(7, data1),
		testFrame(9, data2),
	}

	plan, err := PlanImageTransfer(frames, 4)
	if err != nil {
		t.Fatalf("PlanImageTransfer: %v", err)
	}
	if plan.TotalBytes != 17 {
		t.Fatalf("TotalBytes = %d, want 17", plan.TotalBytes)
	}
	if len(plan.Manifest) != 2 {
		t.Fatalf("len(Manifest) = %d, want 2", len(plan.Manifest))
	}

	m0, m1 := plan.Manifest[0], plan.Manifest[1]
	if m0.TransferID != "img_0" || m0.FrameID != 7 || m0.ChunkCount != 3 || m0.TotalBytes != 10 ||
		m0.SourceWidth != 1920 || m0.SourceHeight != 1200 || m0.ImageWidth != 960 || m0.ImageHeight != 600 ||
		m0.ScalePercent != 50 || m0.Format != rtmedia.FormatJPEG || !m0.Key || m0.Quality != 85 {
		t.Fatalf("unexpected manifest[0]: %#v", m0)
	}
	if m1.TransferID != "img_1" || m1.FrameID != 9 || m1.ChunkCount != 2 || m1.TotalBytes != 7 {
		t.Fatalf("unexpected manifest[1]: %#v", m1)
	}

	type chunkExpect struct {
		transferID string
		frameID    uint64
		index      int
		offset     int
		length     int
		total      int
	}
	wantChunks := []chunkExpect{
		{"img_0", 7, 0, 0, 4, 10},
		{"img_0", 7, 1, 4, 4, 10},
		{"img_0", 7, 2, 8, 2, 10},
		{"img_1", 9, 0, 0, 4, 7},
		{"img_1", 9, 1, 4, 3, 7},
	}
	if len(plan.Chunks) != len(wantChunks) {
		t.Fatalf("len(Chunks) = %d, want %d", len(plan.Chunks), len(wantChunks))
	}
	reconstructed := map[string][]byte{}
	for i, c := range plan.Chunks {
		w := wantChunks[i]
		if c.TransferID != w.transferID || c.FrameID != w.frameID || c.ChunkIndex != w.index ||
			c.Offset != w.offset || len(c.Bytes) != w.length || c.TotalBytes != w.total {
			t.Fatalf("chunk[%d] = {id:%q frame:%d idx:%d off:%d len:%d total:%d}, want %+v",
				i, c.TransferID, c.FrameID, c.ChunkIndex, c.Offset, len(c.Bytes), c.TotalBytes, w)
		}
		if len(c.Bytes) > 4 {
			t.Fatalf("chunk[%d] length %d exceeds maxChunkBytes 4", i, len(c.Bytes))
		}
		reconstructed[c.TransferID] = append(reconstructed[c.TransferID], c.Bytes...)
	}
	if !reflect.DeepEqual(reconstructed["img_0"], data1) {
		t.Fatalf("reconstructed img_0 = %v, want %v", reconstructed["img_0"], data1)
	}
	if !reflect.DeepEqual(reconstructed["img_1"], data2) {
		t.Fatalf("reconstructed img_1 = %v, want %v", reconstructed["img_1"], data2)
	}

	// Deterministic on repeated calls with equal inputs.
	plan2, err := PlanImageTransfer(frames, 4)
	if err != nil {
		t.Fatalf("PlanImageTransfer repeat: %v", err)
	}
	if !reflect.DeepEqual(plan, plan2) {
		t.Fatal("PlanImageTransfer is not deterministic")
	}

	// Exact multiple produces no zero-length trailing chunk.
	exact, err := PlanImageTransfer([]rtmedia.EncodedImage{testFrame(1, []byte("12345678"))}, 4)
	if err != nil {
		t.Fatalf("exact multiple: %v", err)
	}
	if len(exact.Chunks) != 2 || exact.Chunks[0].Offset != 0 || len(exact.Chunks[0].Bytes) != 4 ||
		exact.Chunks[1].Offset != 4 || len(exact.Chunks[1].Bytes) != 4 || exact.Manifest[0].ChunkCount != 2 {
		t.Fatalf("unexpected exact-multiple plan: %#v", exact)
	}

	// Budget larger than the frame yields one chunk.
	single, err := PlanImageTransfer([]rtmedia.EncodedImage{testFrame(2, []byte("abc"))}, 1024)
	if err != nil {
		t.Fatalf("single chunk: %v", err)
	}
	if len(single.Chunks) != 1 || len(single.Chunks[0].Bytes) != 3 || single.Chunks[0].Offset != 0 ||
		single.Manifest[0].ChunkCount != 1 {
		t.Fatalf("unexpected single-chunk plan: %#v", single)
	}

	// Minimum chunk budget 1 works.
	oneByte, err := PlanImageTransfer([]rtmedia.EncodedImage{testFrame(3, []byte{0xaa, 0xbb, 0xcc})}, MinImageChunkBytes)
	if err != nil {
		t.Fatalf("one-byte chunks: %v", err)
	}
	if len(oneByte.Chunks) != 3 {
		t.Fatalf("one-byte chunk count = %d, want 3", len(oneByte.Chunks))
	}
	for i, c := range oneByte.Chunks {
		if c.ChunkIndex != i || c.Offset != i || len(c.Bytes) != 1 {
			t.Fatalf("one-byte chunk[%d] = %#v", i, c)
		}
	}

	// Empty frame list yields an empty, JSON-safe plan.
	empty, err := PlanImageTransfer(nil, 4)
	if err != nil {
		t.Fatalf("empty frames: %v", err)
	}
	if len(empty.Manifest) != 0 || len(empty.Chunks) != 0 || empty.TotalBytes != 0 {
		t.Fatalf("unexpected empty plan: %#v", empty)
	}
	emptyJSON, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty plan: %v", err)
	}
	if string(emptyJSON) != `{"manifest":[],"chunks":[],"totalBytes":0}` {
		t.Fatalf("empty plan JSON = %s", emptyJSON)
	}

	// Chunks own copies of payload bytes.
	orig := []byte("immutable")
	plan, err = PlanImageTransfer([]rtmedia.EncodedImage{testFrame(4, orig)}, 3)
	if err != nil {
		t.Fatalf("copy isolation plan: %v", err)
	}
	orig[0] = 'X'
	if got := plan.Chunks[0].Bytes[0]; got != 'i' {
		t.Fatalf("chunk shares input buffer, got %q", got)
	}
	plan.Chunks[0].Bytes[1] = 'Y'
	if orig[1] != 'm' {
		t.Fatalf("input shares chunk buffer, got %q", orig[1])
	}
}

func TestPlanImageTransferRejectsInvalidInput(t *testing.T) {
	validFrame := testFrame(1, []byte("abcd"))

	for _, maxChunk := range []int{0, -1, -1024} {
		plan, err := PlanImageTransfer([]rtmedia.EncodedImage{validFrame}, maxChunk)
		if err == nil {
			t.Fatalf("maxChunkBytes=%d succeeded with %#v, want error", maxChunk, plan)
		}
		if code := ErrorCode(err); code != CodeInvalidTransferPlan {
			t.Fatalf("maxChunkBytes=%d code = %q, want %q (err=%v)", maxChunk, code, CodeInvalidTransferPlan, err)
		}
		if !reflect.DeepEqual(plan, ImageTransfer{}) {
			t.Fatalf("maxChunkBytes=%d returned non-zero transfer on error: %#v", maxChunk, plan)
		}
	}

	badSize := testFrame(2, []byte("abcd"))
	badSize.ByteSize = 99
	emptyData := testFrame(3, nil)
	badFormat := testFrame(4, []byte("abcd"))
	badFormat.Format = "gif"
	badScale := testFrame(5, []byte("abcd"))
	badScale.ScalePercent = 52

	badFrames := []struct {
		name  string
		frame rtmedia.EncodedImage
	}{
		{"byteSize mismatch", badSize},
		{"empty data", emptyData},
		{"bad format", badFormat},
		{"bad scale", badScale},
	}
	for _, tc := range badFrames {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanImageTransfer([]rtmedia.EncodedImage{validFrame, tc.frame}, 2)
			if err == nil {
				t.Fatalf("invalid frame succeeded with %#v, want error", plan)
			}
			if code := rtmedia.ErrorCode(err); code == "" {
				t.Fatalf("invalid frame error %v is not an rtmedia error", err)
			}
			if !reflect.DeepEqual(plan, ImageTransfer{}) {
				t.Fatalf("invalid frame returned non-zero transfer on error: %#v", plan)
			}
		})
	}
}

func TestPlanImageTransferJSONMetadataNeverContainsImageBytes(t *testing.T) {
	payload := []byte("UNIQUE_RAW_PAYLOAD_abcdefghijklmnopqrstuvwxyz0123456789")
	frame := testFrame(42, payload)
	plan, err := PlanImageTransfer([]rtmedia.EncodedImage{frame}, 8)
	if err != nil {
		t.Fatalf("PlanImageTransfer: %v", err)
	}
	if len(plan.Chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(plan.Chunks))
	}

	metaJSON, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	rawJSON := string(metaJSON)

	if strings.Contains(rawJSON, string(payload)) {
		t.Fatal("transfer JSON contains raw image payload")
	}
	if strings.Contains(rawJSON, base64.StdEncoding.EncodeToString(payload)) {
		t.Fatal("transfer JSON contains base64 of full image payload")
	}
	for i, chunk := range plan.Chunks {
		if strings.Contains(rawJSON, base64.StdEncoding.EncodeToString(chunk.Bytes)) {
			t.Fatalf("transfer JSON contains base64 of chunk %d payload", i)
		}
	}
	if strings.Contains(rawJSON, `"bytes"`) {
		t.Fatalf("transfer JSON contains a bytes field: %s", rawJSON)
	}
	if strings.Contains(rawJSON, `"data"`) {
		t.Fatalf("transfer JSON contains a data field: %s", rawJSON)
	}

	// Chunk metadata marshaled directly must also omit Bytes.
	chunkJSON, err := json.Marshal(plan.Chunks[0])
	if err != nil {
		t.Fatalf("marshal chunk: %v", err)
	}
	var chunkMap map[string]any
	if err := json.Unmarshal(chunkJSON, &chunkMap); err != nil {
		t.Fatalf("unmarshal chunk JSON: %v", err)
	}
	wantChunkKeys := []string{"chunkIndex", "frameId", "offset", "totalBytes", "transferId"}
	if len(chunkMap) != len(wantChunkKeys) {
		t.Fatalf("chunk JSON keys = %#v, want exactly %v", chunkMap, wantChunkKeys)
	}
	for _, key := range wantChunkKeys {
		if _, ok := chunkMap[key]; !ok {
			t.Fatalf("chunk JSON missing key %q: %s", key, chunkJSON)
		}
	}
	if _, ok := chunkMap["bytes"]; ok {
		t.Fatalf("chunk JSON exposes bytes: %s", chunkJSON)
	}

	// Decoded transfer JSON keeps the manifest metadata without image data.
	var decoded map[string]any
	if err := json.Unmarshal(metaJSON, &decoded); err != nil {
		t.Fatalf("unmarshal plan JSON: %v", err)
	}
	manifest, ok := decoded["manifest"].([]any)
	if !ok || len(manifest) != 1 {
		t.Fatalf("manifest JSON = %#v", decoded["manifest"])
	}
	entry := manifest[0].(map[string]any)
	if entry["transferId"] != "img_0" || entry["frameId"] != float64(42) ||
		entry["imageWidth"] != float64(960) || entry["imageHeight"] != float64(600) ||
		entry["scalePercent"] != float64(50) || entry["format"] != "jpeg" {
		t.Fatalf("unexpected manifest JSON entry: %#v", entry)
	}
	if _, ok := entry["data"]; ok {
		t.Fatalf("manifest JSON exposes data: %#v", entry)
	}
	if _, ok := entry["bytes"]; ok {
		t.Fatalf("manifest JSON exposes bytes: %#v", entry)
	}
	chunks, ok := decoded["chunks"].([]any)
	if !ok || len(chunks) != len(plan.Chunks) {
		t.Fatalf("chunks JSON length mismatch: %#v", decoded["chunks"])
	}
	for i, rawChunk := range chunks {
		cm := rawChunk.(map[string]any)
		if _, ok := cm["bytes"]; ok {
			t.Fatalf("chunk %d JSON exposes bytes: %#v", i, cm)
		}
	}
}

func TestDesktopExtensionCapabilities(t *testing.T) {
	caps := ExtensionCapabilities()
	desktop := mustMap(t, caps["desktop"], "caps.desktop")
	if got := mustString(t, desktop, "status", "desktop"); got != "available" {
		t.Fatalf("desktop.status = %q", got)
	}
	obs := mustMap(t, desktop["observation"], "desktop.observation")
	if got := mustString(t, obs, "scope", "desktop.observation"); got != "desktop" {
		t.Fatalf("desktop.observation.scope = %q", got)
	}
	if withheld, ok := obs["passwordValuesWithheld"].(bool); !ok || !withheld {
		t.Fatalf("desktop.observation.passwordValuesWithheld = %#v", obs["passwordValuesWithheld"])
	}
	mouse := mustMap(t, desktop["mouse"], "desktop.mouse")
	if got := mustString(t, mouse, "pointerPath", "desktop.mouse"); got != "SendInput" {
		t.Fatalf("desktop.mouse.pointerPath = %q", got)
	}
	if mustInt(t, mouse, "maxWaitForWindowMs", "desktop.mouse") != MaxDesktopWaitForWindowMs ||
		mustInt(t, mouse, "defaultWaitForWindowMs", "desktop.mouse") != DefaultDesktopWaitForWindowMs {
		t.Fatalf("desktop.mouse wait bounds mismatch: %#v", mouse)
	}
	for _, key := range []string{"globalMethodAllowed", "launchApp"} {
		if v, ok := mouse[key].(bool); !ok || v {
			t.Fatalf("desktop.mouse.%s = %#v, want false", key, mouse[key])
		}
	}
	if mustInt(t, mouse, "maxMoveDurationMs", "desktop.mouse") != MaxDesktopMoveDurationMs ||
		mustInt(t, mouse, "defaultHoverDurationMs", "desktop.mouse") != DefaultDesktopHoverDurationMs ||
		mustInt(t, mouse, "defaultDragDurationMs", "desktop.mouse") != DefaultDesktopDragDurationMs ||
		mustInt(t, mouse, "minMoveSpeedPxPerSec", "desktop.mouse") != MinDesktopPointerSpeedPxPerSec ||
		mustInt(t, mouse, "maxMoveSpeedPxPerSec", "desktop.mouse") != MaxDesktopPointerSpeedPxPerSec ||
		mustInt(t, mouse, "defaultMoveSpeedPxPerSec", "desktop.mouse") != DefaultDesktopPointerSpeedPxPerSec {
		t.Fatalf("desktop.mouse hover/drag/move bounds mismatch: %#v", mouse)
	}
	for _, key := range []string{"protectedTargetConfirmation", "refusesElevatedTarget", "refusesSecureDesktop", "requiresHitTestMatch", "requiresStableForeground", "requiresInteractiveDesktop", "requiresUIPICompatibleIntegrity", "hover", "drag", "move", "dragDestinationMustBeObserved"} {
		if v, ok := mouse[key].(bool); !ok || !v {
			t.Fatalf("desktop.mouse.%s = %#v, want true", key, mouse[key])
		}
	}
	limitations := caps["limitations"].([]map[string]any)
	foundUnavailableDrag := false
	foundShell := false
	for _, lim := range limitations {
		switch mustString(t, lim, "code", "limitations") {
		case "desktop_mouse_drag_hover_unavailable":
			foundUnavailableDrag = true
		case "desktop_shell_uwp_best_effort":
			foundShell = true
		}
	}
	if foundUnavailableDrag || !foundShell {
		t.Fatalf("desktop limitations mismatch: staleDrag=%v shell=%v limitations=%#v", foundUnavailableDrag, foundShell, limitations)
	}
}

func TestDecodeImageChunkParams(t *testing.T) {
	got, err := DecodeImageChunkParams([]byte(`{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":3}`))
	if err != nil {
		t.Fatalf("decode valid chunk params: %v", err)
	}
	if got.ResourceID != "imgres_7" || got.TransferID != "img_0" || got.ChunkIndex != 3 {
		t.Fatalf("decoded chunk params = %#v", got)
	}
	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", `{}`},
		{"unknown", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":0,"extra":1}`},
		{"duplicate", `{"resourceId":"imgres_7","resourceId":"imgres_8","transferId":"img_0","chunkIndex":0}`},
		{"trailing", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":0} {}`},
		{"bad resource", `{"resourceId":"../x","transferId":"img_0","chunkIndex":0}`},
		{"empty resource", `{"resourceId":"","transferId":"img_0","chunkIndex":0}`},
		{"bad transfer", `{"resourceId":"imgres_7","transferId":"img 0","chunkIndex":0}`},
		{"negative index", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":-1}`},
		{"fractional index", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":1.5}`},
		{"string index", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":"0"}`},
		{"huge index", `{"resourceId":"imgres_7","transferId":"img_0","chunkIndex":1048577}`},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := DecodeImageChunkParams([]byte(tc.raw)); err == nil {
				t.Fatalf("DecodeImageChunkParams(%q) succeeded with %#v", tc.raw, got)
			} else if code := ErrorCode(err); code != CodeInvalidParams {
				t.Fatalf("error code = %q, want %q (err=%v)", code, CodeInvalidParams, err)
			}
		})
	}
}
