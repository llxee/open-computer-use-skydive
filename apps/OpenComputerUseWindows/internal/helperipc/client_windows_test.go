//go:build windows

package helperipc

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	fakeHelperEnvMode       = "OCU_FAKE_HELPERIPC_MODE"
	fakeHelperEnvBadVersion = "OCU_FAKE_HELPERIPC_BAD_VERSION"
	fakeHelperEnvHelloError = "OCU_FAKE_HELPERIPC_HELLO_ERROR"
	fakeHelperEnvNoConnect  = "OCU_FAKE_HELPERIPC_NO_CONNECT"
	fakeHelperEnvPIDFile    = "OCU_FAKE_HELPERIPC_PIDFILE"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeHelperEnvMode) == "1" {
		os.Exit(runFakeHelper())
	}
	os.Exit(m.Run())
}

// runFakeHelper runs inside a child copy of the test binary. It connects to
// the runtime's control/media pipes, speaks the hello handshake, and serves a
// small fake command set. It never touches real capture or a real helper.
func runFakeHelper() int {
	if os.Getenv(fakeHelperEnvNoConnect) == "1" {
		return 0
	}
	if pidFile := os.Getenv(fakeHelperEnvPIDFile); pidFile != "" {
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
	}
	controlPipe := os.Getenv("OCU_HELPER_CONTROL_PIPE")
	mediaPipe := os.Getenv("OCU_HELPER_MEDIA_PIPE")
	dialTimeout := 5 * time.Second
	controlConn, err := winio.DialPipe(controlPipe, &dialTimeout)
	if err != nil {
		return 2
	}
	defer controlConn.Close()
	mediaConn, err := winio.DialPipe(mediaPipe, &dialTimeout)
	if err != nil {
		return 3
	}
	defer mediaConn.Close()

	var sendSeq uint64
	writeCtrl := func(payload []byte) bool {
		sendSeq++
		if err := writeFrame(controlConn, FrameTypeControl, sendSeq, payload, time.Now().Add(5*time.Second)); err != nil {
			return false
		}
		return true
	}
	respondCtrl := func(id uint64, result any) bool {
		data, err := json.Marshal(map[string]any{"id": id, "result": result})
		if err != nil {
			return false
		}
		return writeCtrl(data)
	}
	respondError := func(id uint64, code, message string) bool {
		data, err := json.Marshal(map[string]any{
			"id":    id,
			"error": map[string]any{"ocuCode": code, "message": message},
		})
		if err != nil {
			return false
		}
		return writeCtrl(data)
	}

	// Hello handshake: runtime sends request id=1, helper replies result.
	frameType, seq, payload, err := DecodeFrame(controlConn)
	if err != nil || frameType != FrameTypeControl || seq != 1 {
		return 4
	}
	kind, id, method, _, paramsRaw, _, err := UnmarshalMessage(payload)
	if err != nil || kind != "request" || id != 1 || method != "hello" {
		return 5
	}
	params, err := decodeParams(paramsRaw)
	if err != nil {
		return 6
	}
	if protocol, _ := params["protocolVersion"].(string); protocol != "0.1" {
		respondError(id, CodeHelperVersionMismatch, "bad protocol version")
		time.Sleep(20 * time.Millisecond)
		return 0
	}
	token, _ := params["token"].(string)
	expectedToken := os.Getenv("OCU_HELPER_TOKEN")
	if subtle.ConstantTimeCompare([]byte(token), []byte(expectedToken)) != 1 {
		respondError(id, CodeHelperUnavailable, "bad token")
		time.Sleep(20 * time.Millisecond)
		return 0
	}
	expectedPID, _ := strconv.Atoi(os.Getenv("OCU_HELPER_RUNTIME_PID"))
	pidValue, ok := params["runtimePid"].(float64)
	if !ok || int(pidValue) != expectedPID {
		respondError(id, CodeHelperUnavailable, "bad runtime pid")
		time.Sleep(20 * time.Millisecond)
		return 0
	}
	if clientVersion, ok := params["clientVersion"].(string); !ok || clientVersion != os.Getenv("OCU_HELPER_CLIENT_VERSION") {
		respondError(id, CodeHelperUnavailable, "bad client version")
		time.Sleep(20 * time.Millisecond)
		return 0
	}
	if os.Getenv(fakeHelperEnvHelloError) == "1" {
		respondError(id, CodeHelperUnavailable, "fake helper rejected handshake")
		time.Sleep(20 * time.Millisecond)
		return 0
	}

	helloResult := map[string]any{
		"helperVersion":   "0.1.0-fake",
		"apiVersion":      "0.1",
		"protocolVersion": "0.1",
		"capabilities": map[string]any{
			"video": map[string]any{
				"primaryMonitor": map[string]any{"status": "available"},
			},
		},
	}
	if os.Getenv(fakeHelperEnvBadVersion) == "1" {
		helloResult["apiVersion"] = "9.9"
		helloResult["protocolVersion"] = "9.9"
	}
	if !respondCtrl(id, helloResult) {
		return 7
	}

	var mediaSeq uint64
	sendSample := func(index int) bool {
		annexB := []byte{0x00, 0x00, 0x00, 0x01, 0x65, byte(index)}
		if index > 0 {
			annexB = []byte{0x00, 0x00, 0x00, 0x01, 0x41, byte(index)}
		}
		samplePayload, err := EncodeSample(Sample{
			FrameSeq:       uint64(index + 1),
			PtsUs:          uint64(1000 * (index + 1)),
			CaptureStartUs: uint64(900 * (index + 1)),
			EncodeDoneUs:   uint64(950 * (index + 1)),
			Width:          1280,
			Height:         720,
			IsKeyframe:     index == 0,
			DroppedFrames:  uint64(index),
			AnnexB:         annexB,
		})
		if err != nil {
			return false
		}
		mediaSeq++
		return writeFrame(mediaConn, FrameTypeMedia, mediaSeq, samplePayload, time.Now().Add(5*time.Second)) == nil
	}
	sendImage := func(index int) bool {
		imagePayload, err := EncodeImageSample(ImageSample{
			FrameID:          uint64(index + 1),
			PtsUs:            uint64(1000 * (index + 1)),
			CapturedAtUs:     uint64(950 * (index + 1)),
			GeometryRevision: 2,
			SourceWidth:      1280,
			SourceHeight:     720,
			ImageWidth:       640,
			ImageHeight:      360,
			MonitorLeft:      0,
			MonitorTop:       0,
			MonitorRight:     1280,
			MonitorBottom:    720,
			DPI:              96,
			ScalePercent:     50,
			Format:           ImageFormatJPEG,
			Quality:          80,
			DroppedImages:    uint32(index),
			Data:             []byte{0xFF, 0xD8, 0xFF, 0xD9},
		})
		if err != nil {
			return false
		}
		mediaSeq++
		return writeFrame(mediaConn, FrameTypeImage, mediaSeq, imagePayload, time.Now().Add(5*time.Second)) == nil
	}

	expectedReadSeq := uint64(1) // hello request consumed sequence 1
	for {
		frameType, seq, payload, err := DecodeFrame(controlConn)
		if err != nil {
			return 0
		}
		expectedReadSeq++
		if frameType != FrameTypeControl || seq != expectedReadSeq {
			return 8
		}
		kind, id, method, _, paramsRaw, _, err := UnmarshalMessage(payload)
		if err != nil || kind != "request" {
			return 9
		}
		params, err := decodeParams(paramsRaw)
		if err != nil {
			return 10
		}
		switch method {
		case "health.ping":
			if !respondCtrl(id, map[string]any{"nonce": params["nonce"]}) {
				return 0
			}
		case "capabilities.get":
			if !respondCtrl(id, map[string]any{
				"capabilities": map[string]any{
					"video":   map[string]any{"encoder": "mf_h264_hw"},
					"capture": map[string]any{"primaryMonitor": true},
				},
			}) {
				return 0
			}
		case "capture.start":
			if !sendSample(0) || !sendSample(1) || !sendImage(0) {
				return 0
			}
			if !respondCtrl(id, map[string]any{"state": "streaming", "echoOptions": params["options"]}) {
				return 0
			}
		case "capture.stop":
			if !respondCtrl(id, map[string]any{}) {
				return 0
			}
		case "capture.configure":
			if !respondCtrl(id, map[string]any{
				"state":            "configured",
				"appliedToCapture": true,
				"requiresRestart":  false,
				"requested":        params,
			}) {
				return 0
			}
		case "media.feedback":
			if !respondCtrl(id, map[string]any{}) {
				return 0
			}
		case "test.interrupt":
			note, _ := MarshalNotification("capture.interrupted", map[string]any{"reason": "fake"})
			if !writeCtrl(note) {
				return 0
			}
			if !respondCtrl(id, map[string]any{}) {
				return 0
			}
		case "shutdown":
			if !respondCtrl(id, map[string]any{"ok": true}) {
				return 0
			}
			time.Sleep(20 * time.Millisecond)
			return 0
		default:
			if !respondError(id, CodeHelperUnsupported, "unsupported command") {
				return 0
			}
		}
	}
}

func testPipeSDDL(t *testing.T) string {
	t.Helper()
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	return "D:P(A;;GA;;;SY)(A;;GA;;;" + tokenUser.User.Sid.String() + ")"
}

func testOptions(t *testing.T) Options {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	controlPipe, mediaPipe, err := GeneratePipeNames(os.Getpid())
	if err != nil {
		t.Fatalf("GeneratePipeNames: %v", err)
	}
	return Options{
		ExecutablePath:     exe,
		RuntimeVersion:     "test-1.0.0",
		ControlPipe:        controlPipe,
		MediaPipe:          mediaPipe,
		SecurityDescriptor: testPipeSDDL(t),
		RuntimePID:         os.Getpid(),
		ControlTimeout:     3 * time.Second,
		CaptureTimeout:     3 * time.Second,
	}
}

func startFakeHelper(t *testing.T, tweak func(*Options)) *Helper {
	t.Helper()
	t.Setenv(fakeHelperEnvMode, "1")
	opts := testOptions(t)
	if tweak != nil {
		tweak(&opts)
	}
	h, err := Start(opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if h == nil {
		t.Fatal("Start returned nil helper without error")
	}
	t.Cleanup(func() { h.Close() })
	return h
}

func requireHelperError(t *testing.T, err error, wantCode string, wantRetryable bool) *HelperError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var herr *HelperError
	if !errors.As(err, &herr) {
		t.Fatalf("error %v (%T) is not *HelperError", err, err)
	}
	if herr.OcuCode != wantCode || herr.Retryable != wantRetryable {
		t.Fatalf("error = %+v, want ocuCode=%q retryable=%v", herr, wantCode, wantRetryable)
	}
	return herr
}

func receiveMethod(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case method := <-ch:
		return method
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for notification")
		return ""
	}
}

func TestFakeHelperLifecycle(t *testing.T) {
	samples := make(chan Sample, 8)
	images := make(chan ImageSample, 8)
	notifications := make(chan string, 32)
	interrupted := make(chan map[string]any, 4)
	mediaClosed := make(chan error, 4)

	h := startFakeHelper(t, func(opts *Options) {
		opts.OnSample = func(sample Sample) { samples <- sample }
		opts.OnImage = func(sample ImageSample) { images <- sample }
		opts.OnNotification = func(method string, _ map[string]any) { notifications <- method }
		opts.OnInterrupted = func(params map[string]any) { interrupted <- params }
		opts.OnMediaClosed = func(err error) { mediaClosed <- err }
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if !h.Alive() {
		t.Fatal("helper should be alive after Start")
	}
	if h.PID() <= 0 {
		t.Fatalf("helper PID = %d, want > 0", h.PID())
	}
	if h.HelperVersion() != "0.1.0-fake" {
		t.Fatalf("helper version = %q", h.HelperVersion())
	}

	caps := h.Capabilities()
	video, ok := caps["video"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities.video missing: %#v", caps)
	}
	primary, ok := video["primaryMonitor"].(map[string]any)
	if !ok || primary["status"] != "available" {
		t.Fatalf("capabilities.video.primaryMonitor = %#v", video["primaryMonitor"])
	}
	// Mutating the returned copy must not affect cached capabilities.
	video["mutated"] = true
	if _, exists := h.Capabilities()["video"].(map[string]any)["mutated"]; exists {
		t.Fatal("Capabilities returned shared mutable map")
	}

	if err := h.Ping(ctx, "nonce-123"); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	capsFresh, err := h.CapabilitiesGet(ctx)
	if err != nil {
		t.Fatalf("CapabilitiesGet: %v", err)
	}
	freshVideo, ok := capsFresh["video"].(map[string]any)
	if !ok || freshVideo["encoder"] != "mf_h264_hw" {
		t.Fatalf("CapabilitiesGet result = %#v", capsFresh)
	}

	bitrate := 4500
	fps := 30
	if err := h.Feedback(ctx, &bitrate, &fps, true); err != nil {
		t.Fatalf("Feedback with fields: %v", err)
	}
	if err := h.Feedback(ctx, nil, nil, false); err != nil {
		t.Fatalf("Feedback minimal: %v", err)
	}

	startResult, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, nil)
	if err != nil {
		t.Fatalf("CaptureStart: %v", err)
	}
	if startResult["state"] != "streaming" {
		t.Fatalf("CaptureStart result = %#v", startResult)
	}

	// Additive capture.start options pass through the wire unchanged.
	additiveResult, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, map[string]any{
		"scalePercent":     50,
		"maxFps":           5,
		"imageTap":         true,
		"bufferMinFps":     5,
		"imageTapQuality":  85,
		"imageTapMaxBytes": 524288,
	})
	if err != nil {
		t.Fatalf("CaptureStart additive options: %v", err)
	}
	echoOptions, ok := additiveResult["echoOptions"].(map[string]any)
	if !ok || echoOptions["scalePercent"] != float64(50) || echoOptions["maxFps"] != float64(5) ||
		echoOptions["imageTap"] != true || echoOptions["bufferMinFps"] != float64(5) ||
		echoOptions["imageTapQuality"] != float64(85) || echoOptions["imageTapMaxBytes"] != float64(524288) {
		t.Fatalf("CaptureStart additive options echo = %#v", additiveResult["echoOptions"])
	}

	// Invalid additive options are rejected client-side without killing the helper.
	if _, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, map[string]any{"scalePercent": 12}); err == nil {
		t.Fatal("CaptureStart invalid scalePercent succeeded")
	} else {
		requireHelperError(t, err, CodeProtocolInvalidParams, false)
	}
	if _, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, map[string]any{"maxFps": 31}); err == nil {
		t.Fatal("CaptureStart invalid maxFps succeeded")
	} else {
		requireHelperError(t, err, CodeProtocolInvalidParams, false)
	}
	if _, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, map[string]any{"maxFps": 5, "bufferMinFps": 6}); err == nil {
		t.Fatal("CaptureStart conflicting bufferMinFps succeeded")
	} else {
		requireHelperError(t, err, CodeProtocolInvalidParams, false)
	}
	if _, err := h.CaptureStart(ctx, map[string]any{"kind": "primaryMonitor"}, map[string]any{"imageTap": "yes"}); err == nil {
		t.Fatal("CaptureStart invalid imageTap type succeeded")
	} else {
		requireHelperError(t, err, CodeProtocolInvalidParams, false)
	}

	// capture.configure passes additive options through and returns helper fields.
	configureScale := 50
	configureFps := 5
	configureBufferMinFps := 3
	configResult, err := h.CaptureConfigure(ctx, CaptureConfigureOptions{
		ScalePercent: &configureScale,
		MaxFps:       &configureFps,
		BufferMinFps: &configureBufferMinFps,
	})
	if err != nil {
		t.Fatalf("CaptureConfigure: %v", err)
	}
	if configResult["appliedToCapture"] != true {
		t.Fatalf("CaptureConfigure result = %#v", configResult)
	}
	reqFields, ok := configResult["requested"].(map[string]any)
	if !ok || reqFields["scalePercent"] != float64(50) || reqFields["maxFps"] != float64(5) || reqFields["bufferMinFps"] != float64(3) {
		t.Fatalf("CaptureConfigure requested echo = %#v", configResult["requested"])
	}
	badConfigureFps := 0
	if _, err := h.CaptureConfigure(ctx, CaptureConfigureOptions{MaxFps: &badConfigureFps}); err == nil {
		t.Fatal("CaptureConfigure invalid maxFps succeeded")
	} else {
		requireHelperError(t, err, CodeProtocolInvalidParams, false)
	}
	if !h.Alive() {
		t.Fatal("helper should remain alive after client-side validation errors")
	}

	readSample := func() Sample {
		t.Helper()
		select {
		case sample := <-samples:
			return sample
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for media sample")
			return Sample{}
		}
	}
	first := readSample()
	if first.FrameSeq != 1 || !first.IsKeyframe || first.Flags != 1 || first.Width != 1280 || first.Height != 720 || first.SizeBytes != 6 {
		t.Fatalf("first sample = %+v", first)
	}
	if string(first.AnnexB) != string([]byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x00}) {
		t.Fatalf("first sample annex-b = %x", first.AnnexB)
	}
	second := readSample()
	if second.FrameSeq != 2 || second.IsKeyframe || second.Flags != 0 || second.PtsUs != 2000 || second.DroppedFrames != 1 {
		t.Fatalf("second sample = %+v", second)
	}

	readImage := func() ImageSample {
		t.Helper()
		select {
		case image := <-images:
			return image
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for image frame")
			return ImageSample{}
		}
	}
	img := readImage()
	if img.FrameID != 1 || img.PtsUs != 1000 || img.GeometryRevision != 2 ||
		img.SourceWidth != 1280 || img.SourceHeight != 720 || img.ImageWidth != 640 || img.ImageHeight != 360 ||
		img.ScalePercent != 50 || img.Format != ImageFormatJPEG || img.Quality != 80 ||
		img.MonitorRight != 1280 || img.MonitorBottom != 720 || img.DPI != 96 ||
		!bytes.Equal(img.Data, []byte{0xFF, 0xD8, 0xFF, 0xD9}) {
		t.Fatalf("decoded image sample = %+v", img)
	}

	// Generic Call surfaces helper error responses as HelperError without
	// killing the helper.
	if _, err := h.Call(ctx, "does.not.exist", nil); err != nil {
		requireHelperError(t, err, CodeHelperUnsupported, false)
	} else {
		t.Fatal("unknown command should fail")
	}
	if !h.Alive() {
		t.Fatal("helper should remain alive after a command error")
	}

	// Notification path: capture.interrupted sets Interrupted and invokes
	// both OnInterrupted and OnNotification.
	if _, err := h.Call(ctx, "test.interrupt", nil); err != nil {
		t.Fatalf("test.interrupt call: %v", err)
	}
	select {
	case params := <-interrupted:
		if params["reason"] != "fake" {
			t.Fatalf("OnInterrupted params = %#v", params)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnInterrupted")
	}
	if method := receiveMethod(t, notifications); method != "capture.interrupted" {
		t.Fatalf("first notification = %q, want capture.interrupted", method)
	}
	if !h.Interrupted() {
		t.Fatal("Interrupted() should be true after capture.interrupted")
	}

	if err := h.CaptureStop(ctx); err != nil {
		t.Fatalf("CaptureStop: %v", err)
	}
	if h.Interrupted() {
		t.Fatal("CaptureStop should clear interrupted state")
	}

	if err := h.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if h.Alive() {
		t.Fatal("helper should not be alive after Shutdown")
	}
	if err := h.Wait(ctx); err != nil {
		t.Fatalf("Wait after Shutdown: %v", err)
	}
	if _, err := h.Call(ctx, "health.ping", map[string]any{"nonce": "x"}); err == nil {
		t.Fatal("Call after Shutdown should fail")
	} else {
		requireHelperError(t, err, CodeHelperUnavailable, true)
	}
	select {
	case err := <-mediaClosed:
		t.Fatalf("unexpected OnMediaClosed during clean shutdown: %v", err)
	default:
	}
}

func TestStartValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, opts *Options)
	}{
		{
			name: "missing executable",
			mutate: func(t *testing.T, opts *Options) {
				opts.ExecutablePath = filepath.Join(t.TempDir(), "does-not-exist.exe")
			},
		},
		{
			name: "directory executable",
			mutate: func(t *testing.T, opts *Options) {
				opts.ExecutablePath = t.TempDir()
			},
		},
		{
			name: "empty control pipe",
			mutate: func(t *testing.T, opts *Options) {
				opts.ControlPipe = ""
			},
		},
		{
			name: "empty media pipe",
			mutate: func(t *testing.T, opts *Options) {
				opts.MediaPipe = ""
			},
		},
		{
			name: "same pipes",
			mutate: func(t *testing.T, opts *Options) {
				opts.MediaPipe = opts.ControlPipe
			},
		},
		{
			name: "empty security descriptor",
			mutate: func(t *testing.T, opts *Options) {
				opts.SecurityDescriptor = ""
			},
		},
		{
			name: "invalid security descriptor",
			mutate: func(t *testing.T, opts *Options) {
				opts.SecurityDescriptor = "not-an-sddl"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := testOptions(t)
			tc.mutate(t, &opts)
			h, err := Start(opts)
			if h != nil {
				h.Close()
				t.Fatal("Start returned helper on error")
			}
			requireHelperError(t, err, CodeHelperUnavailable, true)
		})
	}
}

func TestStartNoConnectTimeout(t *testing.T) {
	t.Setenv(fakeHelperEnvMode, "1")
	t.Setenv(fakeHelperEnvNoConnect, "1")
	opts := testOptions(t)
	opts.ControlTimeout = 250 * time.Millisecond
	opts.CaptureTimeout = 250 * time.Millisecond
	started := time.Now()
	h, err := Start(opts)
	elapsed := time.Since(started)
	if h != nil {
		h.Close()
		t.Fatal("Start returned helper when helper never connected")
	}
	requireHelperError(t, err, CodeHelperUnavailable, true)
	if elapsed > 4*time.Second {
		t.Fatalf("Start took too long on connect timeout: %v", elapsed)
	}
}

func TestStartVersionMismatch(t *testing.T) {
	t.Setenv(fakeHelperEnvMode, "1")
	t.Setenv(fakeHelperEnvBadVersion, "1")
	opts := testOptions(t)
	h, err := Start(opts)
	if h != nil {
		h.Close()
		t.Fatal("Start returned helper on version mismatch")
	}
	herr := requireHelperError(t, err, CodeHelperVersionMismatch, false)
	if strings.Contains(herr.Error(), "OCU_HELPER_TOKEN") || strings.Contains(herr.Message, "token") {
		t.Fatalf("version mismatch error must not mention token: %v", herr)
	}
}

func TestStartHelloErrorMapping(t *testing.T) {
	t.Setenv(fakeHelperEnvMode, "1")
	t.Setenv(fakeHelperEnvHelloError, "1")
	opts := testOptions(t)
	h, err := Start(opts)
	if h != nil {
		h.Close()
		t.Fatal("Start returned helper when helper rejected handshake")
	}
	herr := requireHelperError(t, err, CodeHelperUnavailable, true)
	if !strings.Contains(herr.Message, "rejected handshake") {
		t.Fatalf("unexpected hello error message %q", herr.Message)
	}
}

func TestCloseStopsHelperProcess(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "helper.pid")
	t.Setenv(fakeHelperEnvPIDFile, pidFile)
	h := startFakeHelper(t, nil)

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read helper pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid helper pid file %q: %v", raw, err)
	}
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	defer windows.CloseHandle(proc) //nolint:errcheck

	h.Close()
	h.Close() // idempotent

	event, err := windows.WaitForSingleObject(proc, 2000)
	if err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("helper process %d still running after Close: event=%d err=%v", pid, event, err)
	}
	if h.Alive() {
		t.Fatal("helper should not be alive after Close")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h.Wait(ctx); err != nil {
		t.Fatalf("Wait after Close: %v", err)
	}
}

func TestHelperEnvironmentFiltersReservedAndFallback(t *testing.T) {
	base := []string{
		"PATH=C:\\Windows\\System32",
		"OCU_HELPER_TOKEN=old-token",
		"ocu_helper_control_pipe=\\\\.\\pipe\\old",
		"OCU_HELPER_STALE=1",
		"OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS=1",
		"OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS_EXTRA=1",
		"KEEP_ME=value",
	}
	entries := helperEnvironment(base, Options{
		ControlPipe:    `\\.\pipe\ctrl`,
		MediaPipe:      `\\.\pipe\media`,
		RuntimeVersion: "1.2.3",
	}, "new-token", 4242)

	values := map[string]string{}
	for _, entry := range entries {
		idx := strings.IndexByte(entry, '=')
		if idx < 0 {
			continue
		}
		key := strings.ToUpper(entry[:idx])
		values[key] = entry[idx+1:]
	}
	if _, exists := values["OCU_HELPER_STALE"]; exists {
		t.Fatalf("stale OCU_HELPER_ entry was not filtered: %#v", entries)
	}
	if _, exists := values["OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS"]; exists {
		t.Fatalf("fallback var was not filtered: %#v", entries)
	}
	if _, exists := values["OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS_EXTRA"]; exists {
		t.Fatalf("fallback prefix var was not filtered: %#v", entries)
	}
	if values["PATH"] != base[0][len("PATH="):] || values["KEEP_ME"] != "value" {
		t.Fatalf("unrelated env was not preserved: %#v", values)
	}
	if values["OCU_HELPER_CONTROL_PIPE"] != `\\.\pipe\ctrl` ||
		values["OCU_HELPER_MEDIA_PIPE"] != `\\.\pipe\media` ||
		values["OCU_HELPER_TOKEN"] != "new-token" ||
		values["OCU_HELPER_RUNTIME_PID"] != "4242" ||
		values["OCU_HELPER_CLIENT_VERSION"] != "1.2.3" {
		t.Fatalf("unexpected helper env values: %#v", values)
	}
}

func TestBuildEnvBlock(t *testing.T) {
	block, err := buildEnvBlock([]string{"A=1", "B=two"})
	if err != nil {
		t.Fatalf("buildEnvBlock: %v", err)
	}
	if len(block) < 3 || block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatalf("environment block must end with double NUL: %v", block)
	}
	var entries []string
	start := 0
	for i := 0; i < len(block); i++ {
		if block[i] == 0 {
			if i > start {
				entries = append(entries, windows.UTF16ToString(block[start:i]))
			}
			start = i + 1
		}
	}
	if len(entries) != 2 || entries[0] != "A=1" || entries[1] != "B=two" {
		t.Fatalf("decoded env block entries = %#v", entries)
	}
}
