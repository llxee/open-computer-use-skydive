package runtimecmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testDiagnosticsCapabilities() Capabilities {
	return Capabilities{
		SpecVersion:            ProtocolVersion,
		MaxControlMessageBytes: MaxControlMessageBytes,
		Media: MediaCapabilities{
			Video: VideoCapabilities{
				PrimaryMonitor: Capability{Status: "available"},
				Window:         unavailable("v0.1_primary_monitor_only"),
				Desktop:        unavailable("v0.1_primary_monitor_only"),
				Audio:          unavailable("phase6_not_implemented"),
			},
		},
		Observe: Capability{Status: "available"},
		Actions: ActionsCapabilities{
			Stream:         Capability{Status: "available"},
			SupportedTypes: []string{"click", "type_text"},
			Wait:           WaitCapabilities{Duration: true, Conditions: false},
			GlobalInput:    unavailable("global_input_disabled"),
		},
		Safety: SafetyCapabilities{
			Confirmation:     HostDialogCapabilities{HostDialog: Capability{Status: "available"}},
			CaptureConsent:   HostDialogCapabilities{HostDialog: Capability{Status: "available"}},
			ProtectedTargets: Capability{Status: "available"},
			WindowsHello:     unavailable("not_implemented"),
			PolicyHook:       unavailable("not_implemented"),
		},
		Transport: TransportCapabilities{
			Control:   Capability{Status: "available"},
			Events:    unavailable("not_implemented"),
			Blob:      unavailable("not_implemented"),
			Reconnect: unavailable("not_implemented"),
		},
		Overlay:           unavailable("not_implemented"),
		Takeover:          unavailable("not_implemented"),
		ToolsOverRealtime: unavailable("v0.1_no_realtime_tools"),
		Limitations: []Limitation{
			{Code: "primary_monitor_only", Severity: "info", Message: "MVP scope is primaryMonitor only."},
			{Code: "image_tap_not_wired", Severity: "unavailable", Message: "Image tap is not wired."},
		},
	}
}

func testDiagnosticsStoppedStatus() Status {
	return Status{
		RuntimePID:        0,
		Version:           "1.2.3",
		ProtocolVersion:   ProtocolVersion,
		Profile:           Profile,
		Platform:          "windows",
		PlatformSupported: true,
		Running:           false,
		State:             "stopped",
		Reason:            "runtime_not_running",
		Listening:         false,
		EndpointPresent:   false,
		NamedPipe:         unavailable("runtime_not_running"),
		Helper:            Capability{Status: "available"},
		Media:             unavailable("helper_not_started"),
		WebRTC:            Capability{Status: "degraded", Reason: "signaling_only_loopback_provisional_not_s1"},
		Network:           unavailable("local_named_pipe_only"),
		Capabilities:      testDiagnosticsCapabilities(),
	}
}

func testDiagnosticsRunningStatus(session any, activeConnectionID *string) Status {
	status := testDiagnosticsStoppedStatus()
	status.RuntimePID = 4242
	status.Running = true
	status.State = "running"
	status.Reason = ""
	status.Listening = true
	status.EndpointPresent = true
	status.NamedPipe = Capability{Status: "available"}
	status.ActiveConnectionID = activeConnectionID
	status.Session = session
	return status
}

func marshalDiagnosticsForTest(t *testing.T, document DiagnosticsDocument) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		t.Fatalf("marshal diagnostics document: %v", err)
	}
	return raw
}

func TestDiagnosticsParseArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"--json"}} {
		options, err := parseDiagnosticsArgs(args)
		if err != nil {
			t.Fatalf("parseDiagnosticsArgs(%v) error: %v", args, err)
		}
		if options.help {
			t.Fatalf("parseDiagnosticsArgs(%v) unexpectedly requested help", args)
		}
	}
	for _, args := range [][]string{{"-h"}, {"--help"}, {"help"}} {
		options, err := parseDiagnosticsArgs(args)
		if err != nil {
			t.Fatalf("parseDiagnosticsArgs(%v) error: %v", args, err)
		}
		if !options.help {
			t.Fatalf("parseDiagnosticsArgs(%v) did not request help", args)
		}
	}
	for _, args := range [][]string{{"--bogus"}, {"extra"}, {"--json", "extra"}, {"--json", "--json"}, {"-h", "--json"}} {
		if _, err := parseDiagnosticsArgs(args); err == nil {
			t.Fatalf("parseDiagnosticsArgs(%v) accepted invalid arguments", args)
		}
	}
}

func TestDiagnosticsDocumentStoppedShapeAndNullSafety(t *testing.T) {
	now := time.Date(2026, 12, 20, 13, 0, 0, 0, time.FixedZone("UTC+1", 3600))
	document := buildDiagnosticsDocument("1.2.3", now, testDiagnosticsStoppedStatus(), false)

	if document.SchemaVersion != DiagnosticsSchemaVersion {
		t.Fatalf("schemaVersion = %q", document.SchemaVersion)
	}
	if document.GeneratedAt != "2026-12-20T12:00:00Z" {
		t.Fatalf("generatedAt = %q, want RFC3339 UTC", document.GeneratedAt)
	}
	if parsed, err := time.Parse(time.RFC3339, document.GeneratedAt); err != nil || parsed.Location() != time.UTC {
		t.Fatalf("generatedAt is not RFC3339 UTC: %q (%v)", document.GeneratedAt, err)
	}
	if document.AppVersion != "1.2.3" || document.ProtocolVersion != ProtocolVersion || document.Profile != Profile {
		t.Fatalf("unexpected header: %+v", document)
	}
	if len(document.SupportedSpecVersions) != 2 || document.SupportedSpecVersions[0] == "" || document.SupportedSpecVersions[1] == "" {
		t.Fatalf("supportedSpecVersions = %#v", document.SupportedSpecVersions)
	}
	if document.Platform == "" || document.Arch == "" || document.Build.GoVersion == "" {
		t.Fatalf("missing platform/arch/build: %+v %+v", document.Build, document)
	}
	if document.Runtime.Running || document.Runtime.State != "stopped" || document.Runtime.Reason != "runtime_not_running" {
		t.Fatalf("unexpected stopped runtime summary: %+v", document.Runtime)
	}
	if document.Runtime.RuntimePID != 0 || document.Runtime.Session != nil || document.Runtime.ActiveConnectionID != nil {
		t.Fatalf("stopped runtime should not report pid/session/connection: %+v", document.Runtime)
	}
	if document.Runtime.StatusSnapshot.Available || document.Runtime.StatusSnapshot.Reason != "runtime_not_running" {
		t.Fatalf("statusSnapshot = %+v", document.Runtime.StatusSnapshot)
	}
	if !containsDiagnosticString(document.Diagnostics.Flags, "runtime_not_running") {
		t.Fatalf("flags missing runtime_not_running: %#v", document.Diagnostics.Flags)
	}
	if !containsDiagnosticString(document.Diagnostics.Flags, "helper_missing") {
		t.Fatalf("flags missing helper_missing: %#v", document.Diagnostics.Flags)
	}
	if document.Diagnostics.RecentErrors.Available || document.Diagnostics.RecentErrors.Reason != "runtime_not_running" || document.Diagnostics.RecentErrors.Items == nil {
		t.Fatalf("recentErrors = %+v", document.Diagnostics.RecentErrors)
	}
	if document.Limitations == nil || len(document.Limitations) == 0 {
		t.Fatalf("limitations = %#v", document.Limitations)
	}
	if document.Capabilities.SpecVersion != ProtocolVersion || document.Capabilities.ActionsStream.Status != "available" {
		t.Fatalf("capabilities summary = %+v", document.Capabilities)
	}
	if document.Helper.ExecutablePresent || document.Helper.LiveCapabilities.Status != "unavailable" || document.Helper.LiveCapabilities.Reason == "" {
		t.Fatalf("helper summary = %+v", document.Helper)
	}

	raw := marshalDiagnosticsForTest(t, document)
	if !json.Valid(raw) {
		t.Fatalf("diagnostics output is not valid JSON: %s", raw)
	}
	for _, want := range []string{
		`"session": null`,
		`"activeConnectionId": null`,
		`"items": []`,
	} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("expected %s in output: %s", want, raw)
		}
	}

	// Zero-value status with nil slices must marshal [] rather than null and
	// must not panic.
	empty := buildDiagnosticsDocument("", now, Status{}, false)
	emptyRaw := marshalDiagnosticsForTest(t, empty)
	if !json.Valid(emptyRaw) {
		t.Fatalf("empty diagnostics JSON invalid: %s", emptyRaw)
	}
	for _, want := range []string{
		`"supportedSpecVersions": [`,
		`"limitations": []`,
		`"items": []`,
		`"flags": [`,
	} {
		if !bytes.Contains(emptyRaw, []byte(want)) {
			t.Fatalf("null-safe output missing %s: %s", want, emptyRaw)
		}
	}
}

func TestDiagnosticsDocumentRunningSummaryAndDeterminism(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	activeID := "conn_live_1"
	session := map[string]any{
		"sessionId":       "ses_abc123",
		"epoch":           int64(2),
		"sessionRevision": int64(7),
		"phase":           "streaming",
		"media":           "streaming",
		"execution":       "idle",
		"metrics": map[string]any{
			"clock": "qpc",
			"media": map[string]any{
				"framesReceived":   int64(12),
				"framesSuppressed": int64(1),
				"captureToEncode": map[string]any{
					"count":       3,
					"minMs":       1.5,
					"avgMs":       2.25,
					"p50Ms":       2.0,
					"p90Ms":       3.0,
					"p95Ms":       3.5,
					"p99Ms":       4.0,
					"maxMs":       5.0,
					"approximate": true,
				},
				"encodeToGoReceive":  map[string]any{"count": 2, "avgMs": 0.75},
				"captureToGoReceive": map[string]any{"count": 1, "maxMs": 4.5},
			},
			"actions": map[string]any{
				"parseToDispatch": map[string]any{"count": 1, "avgMs": 0.5},
			},
		},
		"lastError": map[string]any{
			"ocuCode": "media/capture_lost",
			"message": "Native media helper capture lost",
		},
	}
	status := testDiagnosticsRunningStatus(session, &activeID)
	document := buildDiagnosticsDocument("1.2.3", now, status, true)

	if !document.Runtime.Running || document.Runtime.RuntimePID != 4242 || !document.Runtime.Listening || !document.Runtime.EndpointPresent {
		t.Fatalf("running runtime summary mismatch: %+v", document.Runtime)
	}
	if document.Runtime.ActiveConnectionID == nil || *document.Runtime.ActiveConnectionID != activeID {
		t.Fatalf("activeConnectionId = %v", document.Runtime.ActiveConnectionID)
	}
	if document.Runtime.Session == nil {
		t.Fatal("running session summary missing")
	}
	gotSession := document.Runtime.Session
	if gotSession.SessionID != "ses_abc123" || gotSession.Epoch != 2 || gotSession.SessionRevision != 7 {
		t.Fatalf("session identity = %+v", gotSession)
	}
	if gotSession.Phase != "streaming" || gotSession.Media != "streaming" || gotSession.Execution != "idle" {
		t.Fatalf("session enums = %+v", gotSession)
	}
	if gotSession.Metrics.Clock != "qpc" || gotSession.Metrics.Media.FramesReceived != 12 || gotSession.Metrics.Media.FramesSuppressed != 1 {
		t.Fatalf("metrics summary = %+v", gotSession.Metrics)
	}
	if gotSession.Metrics.Media.CaptureToEncode.Count != 3 || gotSession.Metrics.Media.CaptureToEncode.AvgMs != 2.25 || !gotSession.Metrics.Media.CaptureToEncode.Approximate {
		t.Fatalf("latency stats = %+v", gotSession.Metrics.Media.CaptureToEncode)
	}
	if gotSession.Metrics.Actions.ParseToDispatch.AvgMs != 0.5 {
		t.Fatalf("action metrics = %+v", gotSession.Metrics.Actions)
	}
	if !document.Runtime.StatusSnapshot.Available || document.Runtime.StatusSnapshot.Reason != "" {
		t.Fatalf("statusSnapshot = %+v", document.Runtime.StatusSnapshot)
	}
	if !document.Diagnostics.RecentErrors.Available || document.Diagnostics.RecentErrors.Source != "status_snapshot" {
		t.Fatalf("recentErrors = %+v", document.Diagnostics.RecentErrors)
	}
	if len(document.Diagnostics.RecentErrors.Items) != 1 || document.Diagnostics.RecentErrors.Items[0].OCUCode != "media/capture_lost" {
		t.Fatalf("recentErrors items = %+v", document.Diagnostics.RecentErrors.Items)
	}
	if containsDiagnosticString(document.Diagnostics.Flags, "runtime_not_running") {
		t.Fatalf("running runtime must not set runtime_not_running: %#v", document.Diagnostics.Flags)
	}
	if !document.Helper.ExecutablePresent || document.Helper.Status != "available" {
		t.Fatalf("helper summary = %+v", document.Helper)
	}

	first := marshalDiagnosticsForTest(t, document)
	second := buildDiagnosticsDocument("1.2.3", now, status, true)
	again := marshalDiagnosticsForTest(t, second)
	if !bytes.Equal(first, again) {
		t.Fatalf("diagnostics output is not deterministic\nfirst=%s\nagain=%s", first, again)
	}
	assertDiagnosticsKeyOrder(t, first, []string{
		"schemaVersion", "generatedAt", "appVersion", "build", "protocolVersion", "profile",
		"supportedSpecVersions", "platform", "arch", "runtime", "helper", "capabilities",
		"limitations", "diagnostics",
	})
}

func TestDiagnosticsRedactionAndPathFiltering(t *testing.T) {
	const (
		secret  = "sk-SENTINELDIAGSECRET42"
		userDir = `C:\Users\alice\Documents\private.txt`
		posix   = "/home/alice/private/notes.txt"
	)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	activeID := secret
	session := map[string]any{
		"sessionId":       secret,
		"epoch":           int64(2),
		"sessionRevision": int64(3),
		"phase":           "attached",
		"media":           "stopped",
		"execution":       "idle",
		"prompt":          "SENTINEL_PROMPT_42",
		"observations":    []any{"SENTINEL_OBSERVATION_42"},
		"actionText":      "type_text SENTINEL_ACTION_42",
		"imageBase64":     "SENTINEL_IMAGE_42",
		"endpointToken":   secret,
		"pipeName":        `\\.\pipe\ocu-runtime-secret-pipe`,
		"lastError": map[string]any{
			"ocuCode": "media/capture_lost",
			"message": "password=hunter2 type_text=SENTINEL_ACTION_42 Bearer " + secret + " at " + userDir + " and " + posix,
		},
	}
	status := testDiagnosticsRunningStatus(session, &activeID)
	status.Capabilities.Limitations = []Limitation{
		{
			Code:     "helper_missing",
			Severity: "unavailable",
			Message:  "helper at " + userDir + " token=" + secret + " prompt=SENTINEL_PROMPT_42",
		},
	}
	status.Version = secret
	document := buildDiagnosticsDocument(secret, now, status, true)
	raw := marshalDiagnosticsForTest(t, document)
	output := string(raw)

	for _, forbidden := range []string{
		"SENTINELDIAGSECRET42",
		"SENTINEL_PROMPT_42",
		"SENTINEL_OBSERVATION_42",
		"SENTINEL_ACTION_42",
		"SENTINEL_IMAGE_42",
		"hunter2",
		`C:\Users`,
		"alice",
		"/home/alice",
		"ocu-runtime-secret-pipe",
		"prompt\"",
		"observations\"",
		"actionText\"",
		"imageBase64\"",
		"endpointToken\"",
		"pipeName\"",
	} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("diagnostics output leaked %q:\n%s", forbidden, output)
		}
	}
	if !document.Runtime.StatusSnapshot.Available || document.Runtime.Session == nil {
		t.Fatalf("running session summary should still be present after redaction: %+v", document.Runtime)
	}
	if document.Runtime.ActiveConnectionID == nil || *document.Runtime.ActiveConnectionID != diagnosticRedacted {
		t.Fatalf("activeConnectionId was not redacted: %v", document.Runtime.ActiveConnectionID)
	}
	if len(document.Diagnostics.RecentErrors.Items) != 1 {
		t.Fatalf("recentErrors = %+v", document.Diagnostics.RecentErrors)
	}
	message := document.Diagnostics.RecentErrors.Items[0].Message
	if strings.Contains(message, "hunter2") || strings.Contains(message, "SENTINEL") || strings.Contains(message, `C:\`) || strings.Contains(message, "/home/") {
		t.Fatalf("recent error message leaked sensitive content: %q", message)
	}
	if !strings.Contains(message, "[redacted]") {
		t.Fatalf("recent error message missing redaction marker: %q", message)
	}
}

func TestDiagnosticsCLIJSONAndHelp(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var out bytes.Buffer
	if err := Run([]string{"diagnostics", "--json"}, &out, "test-version"); err != nil {
		t.Fatalf("runtime diagnostics --json failed: %v", err)
	}
	var document DiagnosticsDocument
	if err := json.Unmarshal(out.Bytes(), &document); err != nil {
		t.Fatalf("runtime diagnostics output is not valid JSON: %v\n%s", err, out.String())
	}
	if document.SchemaVersion != DiagnosticsSchemaVersion || document.AppVersion != "test-version" {
		t.Fatalf("unexpected diagnostics header: %+v", document)
	}
	if document.ProtocolVersion != ProtocolVersion || document.Profile != Profile {
		t.Fatalf("unexpected protocol/profile: %+v", document)
	}
	if document.Limitations == nil || document.Diagnostics.Flags == nil || document.Diagnostics.Warnings == nil || document.Diagnostics.RecentErrors.Items == nil {
		t.Fatalf("CLI diagnostics contains nil collections: %+v", document)
	}
	if _, err := time.Parse(time.RFC3339, document.GeneratedAt); err != nil {
		t.Fatalf("generatedAt is not RFC3339: %q (%v)", document.GeneratedAt, err)
	}

	// Default output is also the JSON document.
	var defaultOut bytes.Buffer
	if err := Run([]string{"diagnostics"}, &defaultOut, "test-version"); err != nil {
		t.Fatalf("runtime diagnostics failed: %v", err)
	}
	var defaultDocument DiagnosticsDocument
	if err := json.Unmarshal(defaultOut.Bytes(), &defaultDocument); err != nil {
		t.Fatalf("default diagnostics output is not valid JSON: %v\n%s", err, defaultOut.String())
	}
	if defaultDocument.SchemaVersion != DiagnosticsSchemaVersion {
		t.Fatalf("default diagnostics schemaVersion = %q", defaultDocument.SchemaVersion)
	}

	var help bytes.Buffer
	if err := Run([]string{"diagnostics", "--help"}, &help, "test-version"); err != nil {
		t.Fatalf("runtime diagnostics --help failed: %v", err)
	}
	if !strings.Contains(help.String(), "runtime diagnostics") {
		t.Fatalf("diagnostics help missing command usage: %s", help.String())
	}

	var bad bytes.Buffer
	if err := Run([]string{"diagnostics", "--bogus"}, &bad, "test-version"); err == nil {
		t.Fatal("runtime diagnostics accepted invalid flag")
	}
}

func containsDiagnosticString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func assertDiagnosticsKeyOrder(t *testing.T, raw []byte, keys []string) {
	t.Helper()
	previous := -1
	for _, key := range keys {
		index := bytes.Index(raw, []byte(`"`+key+`":`))
		if index < 0 {
			t.Fatalf("missing JSON key %q in output: %s", key, raw)
		}
		if index <= previous {
			t.Fatalf("JSON key %q out of deterministic order in output: %s", key, raw)
		}
		previous = index
	}
}
