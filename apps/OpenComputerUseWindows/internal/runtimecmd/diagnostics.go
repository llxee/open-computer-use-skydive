package runtimecmd

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const (
	// DiagnosticsSchemaVersion is the stable schema identifier for the
	// sanitized `runtime diagnostics` JSON document.
	DiagnosticsSchemaVersion = "ocu.runtime.diagnostics.v1"

	diagnosticRedacted = "[redacted]"
	maxDiagnosticInt64 = int64(1 << 62)
)

// DiagnosticsBuild identifies the Go toolchain used for this build without
// exposing local paths.
type DiagnosticsBuild struct {
	GoVersion string `json:"goVersion"`
	Compiler  string `json:"compiler"`
}

// DiagnosticsStatusSnapshot reports whether a live session/connection summary
// from the runtime's owner-only status.json sidecar was incorporated.
type DiagnosticsStatusSnapshot struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// DiagnosticsLatencyStats mirrors the timing-only histogram summary emitted by
// runtime.state. Values are milliseconds and never include payloads.
type DiagnosticsLatencyStats struct {
	Count       int64   `json:"count"`
	MinMs       float64 `json:"minMs"`
	AvgMs       float64 `json:"avgMs"`
	P50Ms       float64 `json:"p50Ms"`
	P90Ms       float64 `json:"p90Ms"`
	P95Ms       float64 `json:"p95Ms"`
	P99Ms       float64 `json:"p99Ms"`
	MaxMs       float64 `json:"maxMs"`
	Approximate bool    `json:"approximate"`
}

// DiagnosticsMediaMetrics is the safe media timing/count summary.
type DiagnosticsMediaMetrics struct {
	FramesReceived     int64                   `json:"framesReceived"`
	FramesSuppressed   int64                   `json:"framesSuppressed"`
	CaptureToEncode    DiagnosticsLatencyStats `json:"captureToEncode"`
	EncodeToGoReceive  DiagnosticsLatencyStats `json:"encodeToGoReceive"`
	CaptureToGoReceive DiagnosticsLatencyStats `json:"captureToGoReceive"`
}

// DiagnosticsActionMetrics is the safe action timing summary.
type DiagnosticsActionMetrics struct {
	ParseToDispatch DiagnosticsLatencyStats `json:"parseToDispatch"`
}

// DiagnosticsMetrics mirrors the safe timing metrics subset.
type DiagnosticsMetrics struct {
	Clock   string                   `json:"clock"`
	Media   DiagnosticsMediaMetrics  `json:"media"`
	Actions DiagnosticsActionMetrics `json:"actions"`
}

// DiagnosticsSession is the allowlisted live session summary. Unknown fields
// from status.json are dropped rather than forwarded.
type DiagnosticsSession struct {
	SessionID       string             `json:"sessionId"`
	Epoch           int64              `json:"epoch"`
	SessionRevision int64              `json:"sessionRevision"`
	Phase           string             `json:"phase"`
	Media           string             `json:"media"`
	Execution       string             `json:"execution"`
	Metrics         DiagnosticsMetrics `json:"metrics"`
}

// DiagnosticsRuntime is the sanitized runtime status summary.
type DiagnosticsRuntime struct {
	Running            bool                      `json:"running"`
	State              string                    `json:"state"`
	Reason             string                    `json:"reason,omitempty"`
	RuntimePID         int                       `json:"runtimePid"`
	Version            string                    `json:"version"`
	ProtocolVersion    string                    `json:"protocolVersion"`
	Profile            string                    `json:"profile"`
	PlatformSupported  bool                      `json:"platformSupported"`
	Listening          bool                      `json:"listening"`
	EndpointPresent    bool                      `json:"endpointPresent"`
	NamedPipe          Capability                `json:"namedPipe"`
	Media              Capability                `json:"media"`
	WebRTC             Capability                `json:"webrtc"`
	Network            Capability                `json:"network"`
	ActiveConnectionID *string                   `json:"activeConnectionId"`
	Session            *DiagnosticsSession       `json:"session"`
	StatusSnapshot     DiagnosticsStatusSnapshot `json:"statusSnapshot"`
}

// DiagnosticsHelper summarizes helper availability without exposing paths,
// versions, hashes, or signatures that are not safely obtainable from status.
type DiagnosticsHelper struct {
	Status            string     `json:"status"`
	Reason            string     `json:"reason,omitempty"`
	ExecutablePresent bool       `json:"executablePresent"`
	LiveCapabilities  Capability `json:"liveCapabilities"`
}

// DiagnosticsCapabilities is a compact, status-only capability summary.
type DiagnosticsCapabilities struct {
	SpecVersion            string     `json:"specVersion"`
	MaxControlMessageBytes int        `json:"maxControlMessageBytes"`
	PrimaryMonitor         Capability `json:"primaryMonitor"`
	Observe                Capability `json:"observe"`
	ActionsStream          Capability `json:"actionsStream"`
	ActionsWaitDuration    bool       `json:"actionsWaitDuration"`
	ActionsWaitConditions  bool       `json:"actionsWaitConditions"`
	GlobalInput            Capability `json:"globalInput"`
	Overlay                Capability `json:"overlay"`
	Takeover               Capability `json:"takeover"`
	SafetyConfirmation     Capability `json:"safetyConfirmation"`
	SafetyCaptureConsent   Capability `json:"safetyCaptureConsent"`
	TransportControl       Capability `json:"transportControl"`
	ToolsOverRealtime      Capability `json:"toolsOverRealtime"`
}

// DiagnosticsErrorItem is one sanitized error summary entry.
type DiagnosticsErrorItem struct {
	OCUCode string `json:"ocuCode,omitempty"`
	Message string `json:"message"`
}

// DiagnosticsRecentErrors honestly reports whether a recent error summary was
// available through the existing status path.
type DiagnosticsRecentErrors struct {
	Available bool                   `json:"available"`
	Source    string                 `json:"source"`
	Reason    string                 `json:"reason,omitempty"`
	Items     []DiagnosticsErrorItem `json:"items"`
}

// DiagnosticsWarning is one machine-coded diagnostic warning.
type DiagnosticsWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// DiagnosticsSection contains diagnostic flags, warnings, and recent error
// summaries. It never contains raw logs.
type DiagnosticsSection struct {
	Flags        []string                `json:"flags"`
	Warnings     []DiagnosticsWarning    `json:"warnings"`
	RecentErrors DiagnosticsRecentErrors `json:"recentErrors"`
}

// DiagnosticsDocument is the single sanitized diagnostic JSON document emitted
// by `runtime diagnostics [--json]`. Struct fields define deterministic JSON
// key order; it never contains secrets, prompts, observations, action text,
// media payloads, raw logs, or machine paths.
type DiagnosticsDocument struct {
	SchemaVersion         string                  `json:"schemaVersion"`
	GeneratedAt           string                  `json:"generatedAt"`
	AppVersion            string                  `json:"appVersion"`
	Build                 DiagnosticsBuild        `json:"build"`
	ProtocolVersion       string                  `json:"protocolVersion"`
	Profile               string                  `json:"profile"`
	SupportedSpecVersions []string                `json:"supportedSpecVersions"`
	Platform              string                  `json:"platform"`
	Arch                  string                  `json:"arch"`
	Runtime               DiagnosticsRuntime      `json:"runtime"`
	Helper                DiagnosticsHelper       `json:"helper"`
	Capabilities          DiagnosticsCapabilities `json:"capabilities"`
	Limitations           []Limitation            `json:"limitations"`
	Diagnostics           DiagnosticsSection      `json:"diagnostics"`
}

type diagnosticsOptions struct {
	help bool
}

type diagnosticsSessionParse struct {
	session   *DiagnosticsSession
	invalid   bool
	lastError *DiagnosticsErrorItem
}

var (
	reDiagWindowsPath = regexp.MustCompile(`(?i)\b[A-Za-z]:[\\/][^\s"']*`)
	reDiagUNCPath     = regexp.MustCompile(`\\\\[^\s"']+`)
	reDiagEnvPath     = regexp.MustCompile(`(?i)%[A-Za-z0-9_]+%[\\/][^\s"']*`)
	reDiagTildePath   = regexp.MustCompile(`~[\\/][^\s"']+`)
	reDiagPOSIXPath   = regexp.MustCompile(`(?:^|[\s(\[])/(?:[A-Za-z0-9._-]+/)+[A-Za-z0-9._-]*`)
	reDiagSensitiveKV = regexp.MustCompile(`(?i)\b(prompt|prompts|body|content|observations?|action[_-]?text|raw[_-]?params|params|payload|images?|imageBase64|type[_-]?text|set[_-]?value|text|value|data)\b\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,;]+)`)
)

func parseDiagnosticsArgs(args []string) (diagnosticsOptions, error) {
	switch len(args) {
	case 0:
		return diagnosticsOptions{}, nil
	case 1:
		switch args[0] {
		case "--json":
			return diagnosticsOptions{}, nil
		case "-h", "--help", "help":
			return diagnosticsOptions{help: true}, nil
		}
	}
	return diagnosticsOptions{}, fmt.Errorf("runtime diagnostics accepts only --json or --help")
}

func runDiagnosticsCommand(args []string, stdout io.Writer, version string) error {
	options, err := parseDiagnosticsArgs(args)
	if err != nil {
		// Keep scripted CLI callers able to distinguish usage errors (2) from
		// runtime failures without changing legacy commands. Unit tests pass a
		// buffer instead of os.Stdout and receive the error directly.
		if stdout == os.Stdout {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return err
	}
	if options.help {
		fmt.Fprint(stdout, HelpText())
		return nil
	}
	document := collectDiagnosticsDocument(version, time.Now())
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(encoded))
	return err
}

func collectDiagnosticsDocument(version string, now time.Time) DiagnosticsDocument {
	status := probeStatus(version)
	return buildDiagnosticsDocument(version, now, status, diagnosticsHelperExecutablePresent())
}

func buildDiagnosticsDocument(version string, now time.Time, status Status, helperPresent bool) DiagnosticsDocument {
	appVersion := sanitizeRequiredIdentifier(version, 64, "unknown")
	platform := sanitizeRequiredIdentifier(runtime.GOOS, 16, "unknown")
	arch := sanitizeRequiredIdentifier(runtime.GOARCH, 16, "unknown")
	protocolVersion := sanitizeRequiredIdentifier(status.ProtocolVersion, 16, ProtocolVersion)
	profile := sanitizeProfile(status.Profile, Profile)
	runtimeVersion := sanitizeRequiredIdentifier(status.Version, 64, appVersion)

	parsedSession := parseDiagnosticsSession(status.Session)
	activeConnectionID := sanitizeOptionalID(status.ActiveConnectionID)
	snapshotAvailable := parsedSession.session != nil || activeConnectionID != nil
	snapshotReason := ""
	if !snapshotAvailable {
		switch {
		case !status.Running && !status.PlatformSupported:
			snapshotReason = "platform_not_supported"
		case !status.Running:
			snapshotReason = "runtime_not_running"
		case status.State == "stopping":
			snapshotReason = "runtime_stopping"
		case parsedSession.invalid:
			snapshotReason = "status_snapshot_invalid"
		default:
			snapshotReason = "no_live_session_summary"
		}
	}

	limitations := sanitizeDiagnosticsLimitations(status.Capabilities.Limitations)
	flags, warnings := buildDiagnosticsHealth(status, helperPresent, limitations, parsedSession.invalid)
	recentErrors := buildDiagnosticsRecentErrors(status.Running, parsedSession)

	helperStatus := normalizedCapability(Capability{
		Status: status.Helper.Status,
		Reason: status.Helper.Reason,
	}, "not_reported")
	helperLiveReason := diagnosticsLiveHelperCapabilityReason(status.PlatformSupported, helperPresent)

	return DiagnosticsDocument{
		SchemaVersion: DiagnosticsSchemaVersion,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		AppVersion:    appVersion,
		Build: DiagnosticsBuild{
			GoVersion: sanitizeRequiredIdentifier(runtime.Version(), 64, "unknown"),
			Compiler:  sanitizeRequiredIdentifier(runtime.Compiler, 32, "unknown"),
		},
		ProtocolVersion:       protocolVersion,
		Profile:               profile,
		SupportedSpecVersions: []string{rtproto.SpecVersionV1, rtproto.SpecVersionV2},
		Platform:              platform,
		Arch:                  arch,
		Runtime: DiagnosticsRuntime{
			Running:            status.Running,
			State:              normalizeDiagnosticEnum(status.State, diagnosticRuntimeStates, "unknown"),
			Reason:             sanitizeDiagnosticIdentifier(status.Reason, 64),
			RuntimePID:         safeNonNegativeInt(status.RuntimePID),
			Version:            runtimeVersion,
			ProtocolVersion:    protocolVersion,
			Profile:            profile,
			PlatformSupported:  status.PlatformSupported,
			Listening:          status.Listening,
			EndpointPresent:    status.EndpointPresent,
			NamedPipe:          normalizedCapability(status.NamedPipe, "not_reported"),
			Media:              normalizedCapability(status.Media, "not_reported"),
			WebRTC:             normalizedCapability(status.WebRTC, "not_reported"),
			Network:            normalizedCapability(status.Network, "not_reported"),
			ActiveConnectionID: activeConnectionID,
			Session:            parsedSession.session,
			StatusSnapshot: DiagnosticsStatusSnapshot{
				Available: snapshotAvailable,
				Reason:    snapshotReason,
			},
		},
		Helper: DiagnosticsHelper{
			Status:            helperStatus.Status,
			Reason:            helperStatus.Reason,
			ExecutablePresent: helperPresent,
			LiveCapabilities: Capability{
				Status: "unavailable",
				Reason: helperLiveReason,
			},
		},
		Capabilities: buildDiagnosticsCapabilities(status.Capabilities),
		Limitations:  limitations,
		Diagnostics: DiagnosticsSection{
			Flags:        flags,
			Warnings:     warnings,
			RecentErrors: recentErrors,
		},
	}
}

var (
	diagnosticCapabilityStatuses = map[string]struct{}{
		"available":   {},
		"degraded":    {},
		"unavailable": {},
	}
	diagnosticRuntimeStates = map[string]struct{}{
		"stopped":     {},
		"starting":    {},
		"running":     {},
		"stopping":    {},
		"degraded":    {},
		"unsupported": {},
	}
	diagnosticSessionPhases = map[string]struct{}{
		"attached":         {},
		"streaming":        {},
		"acting":           {},
		"paused":           {},
		"awaiting_consent": {},
		"ended":            {},
	}
	diagnosticSessionMedia = map[string]struct{}{
		"stopped":   {},
		"starting":  {},
		"streaming": {},
		"degraded":  {},
	}
	diagnosticSessionExecution = map[string]struct{}{
		"idle":             {},
		"running":          {},
		"awaiting_consent": {},
		"paused":           {},
	}
	diagnosticSeverities = map[string]struct{}{
		"info":        {},
		"degraded":    {},
		"unavailable": {},
	}
)

func buildDiagnosticsCapabilities(caps Capabilities) DiagnosticsCapabilities {
	specVersion := sanitizeRequiredIdentifier(caps.SpecVersion, 16, ProtocolVersion)
	maxBytes := caps.MaxControlMessageBytes
	if maxBytes <= 0 {
		maxBytes = MaxControlMessageBytes
	}
	return DiagnosticsCapabilities{
		SpecVersion:            specVersion,
		MaxControlMessageBytes: maxBytes,
		PrimaryMonitor:         normalizedCapability(caps.Media.Video.PrimaryMonitor, "not_reported"),
		Observe:                normalizedCapability(caps.Observe, "not_reported"),
		ActionsStream:          normalizedCapability(caps.Actions.Stream, "not_reported"),
		ActionsWaitDuration:    caps.Actions.Wait.Duration,
		ActionsWaitConditions:  caps.Actions.Wait.Conditions,
		GlobalInput:            normalizedCapability(caps.Actions.GlobalInput, "not_reported"),
		Overlay:                normalizedCapability(caps.Overlay, "not_reported"),
		Takeover:               normalizedCapability(caps.Takeover, "not_reported"),
		SafetyConfirmation:     normalizedCapability(caps.Safety.Confirmation.HostDialog, "not_reported"),
		SafetyCaptureConsent:   normalizedCapability(caps.Safety.CaptureConsent.HostDialog, "not_reported"),
		TransportControl:       normalizedCapability(caps.Transport.Control, "not_reported"),
		ToolsOverRealtime:      normalizedCapability(caps.ToolsOverRealtime, "not_reported"),
	}
}

func buildDiagnosticsHealth(status Status, helperPresent bool, limitations []Limitation, sessionInvalid bool) ([]string, []DiagnosticsWarning) {
	flagSet := map[string]struct{}{}
	warningMap := map[string]string{}
	addFlag := func(code string) {
		if code != "" {
			flagSet[code] = struct{}{}
		}
	}
	addWarning := func(code, message string) {
		if code == "" || message == "" {
			return
		}
		if _, exists := warningMap[code]; !exists {
			warningMap[code] = sanitizeDiagnosticMessage(message, 512)
		}
	}

	if !status.Running {
		addFlag("runtime_not_running")
		addWarning("runtime_not_running", "Realtime runtime is not running; live runtime state and session diagnostics are unavailable.")
	} else if status.State == "stopping" {
		addFlag("runtime_stopping")
		addWarning("runtime_stopping", "Realtime runtime is stopping.")
	} else if !status.Listening {
		addFlag("runtime_endpoint_unavailable")
		addWarning("runtime_endpoint_unavailable", "Realtime runtime is running but its local endpoint is not listening.")
	}
	if !status.PlatformSupported {
		addFlag("platform_not_supported")
		addWarning("platform_not_supported", "Realtime runtime is unsupported on this platform.")
	}
	if status.Reason == "identity_unavailable" {
		addFlag("runtime_identity_unavailable")
		addWarning("runtime_identity_unavailable", "The current user identity could not be resolved for runtime discovery.")
	}
	if status.EndpointPresent && !status.Running {
		addFlag("stale_endpoint_present")
		addWarning("stale_endpoint_present", "A runtime endpoint file is present even though the runtime is not running.")
	}
	if sessionInvalid {
		addFlag("status_snapshot_invalid")
		addWarning("status_snapshot_invalid", "The runtime status snapshot contained an invalid session summary and it was omitted.")
	}

	helper := normalizedCapability(Capability{Status: status.Helper.Status, Reason: status.Helper.Reason}, "not_reported")
	if status.PlatformSupported {
		if !helperPresent || (helper.Status == "unavailable" && helper.Reason == "helper_missing") {
			addFlag("helper_missing")
			addWarning("helper_missing", "Native helper executable is missing from the runtime directory.")
		} else if helper.Status == "degraded" {
			addFlag("helper_degraded")
			addWarning("helper_degraded", withDiagnosticReason("Native helper is degraded", helper.Reason))
		} else if helper.Status == "unavailable" {
			addFlag("helper_unavailable")
			addWarning("helper_unavailable", withDiagnosticReason("Native helper is unavailable", helper.Reason))
		}
	}

	media := normalizedCapability(status.Media, "not_reported")
	switch media.Status {
	case "degraded":
		addFlag("media_degraded")
		addWarning("media_degraded", withDiagnosticReason("Media capture is degraded", media.Reason))
	case "unavailable":
		addFlag("media_unavailable")
		addWarning("media_unavailable", withDiagnosticReason("Media capture is unavailable", media.Reason))
	}
	webrtc := normalizedCapability(status.WebRTC, "not_reported")
	switch webrtc.Status {
	case "degraded":
		addFlag("webrtc_degraded")
		addWarning("webrtc_degraded", withDiagnosticReason("WebRTC transport is degraded", webrtc.Reason))
	case "unavailable":
		addFlag("webrtc_unavailable")
		addWarning("webrtc_unavailable", withDiagnosticReason("WebRTC transport is unavailable", webrtc.Reason))
	}

	for _, limitation := range limitations {
		if limitation.Severity == "degraded" || limitation.Severity == "unavailable" {
			addWarning(limitation.Code, limitation.Message)
		}
	}

	flags := make([]string, 0, len(flagSet))
	for code := range flagSet {
		flags = append(flags, code)
	}
	sort.Strings(flags)

	codes := make([]string, 0, len(warningMap))
	for code := range warningMap {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	warnings := make([]DiagnosticsWarning, 0, len(codes))
	for _, code := range codes {
		message := warningMap[code]
		if message == "" {
			message = code
		}
		warnings = append(warnings, DiagnosticsWarning{Code: code, Message: message})
	}
	return flags, warnings
}

func withDiagnosticReason(prefix, reason string) string {
	if reason == "" {
		return prefix + "."
	}
	return prefix + " (" + reason + ")."
}

func buildDiagnosticsRecentErrors(running bool, parsed diagnosticsSessionParse) DiagnosticsRecentErrors {
	items := make([]DiagnosticsErrorItem, 0, 1)
	if parsed.lastError != nil {
		items = append(items, *parsed.lastError)
	}
	if len(items) > 0 {
		return DiagnosticsRecentErrors{
			Available: true,
			Source:    "status_snapshot",
			Items:     items,
		}
	}
	reason := "recent_errors_not_exposed_by_status_snapshot"
	if !running {
		reason = "runtime_not_running"
	}
	return DiagnosticsRecentErrors{
		Available: false,
		Source:    "unavailable",
		Reason:    reason,
		Items:     []DiagnosticsErrorItem{},
	}
}

func parseDiagnosticsSession(value any) diagnosticsSessionParse {
	if value == nil {
		return diagnosticsSessionParse{}
	}
	sessionMap, ok := value.(map[string]any)
	if !ok {
		return diagnosticsSessionParse{invalid: true}
	}
	revision := diagnosticsNonNegativeInt64(sessionMap["sessionRevision"])
	if _, ok := sessionMap["sessionRevision"]; !ok {
		revision = diagnosticsNonNegativeInt64(sessionMap["revision"])
	}
	session := &DiagnosticsSession{
		SessionID:       sanitizeDiagnosticIdentifier(stringFromAny(sessionMap["sessionId"]), 128),
		Epoch:           diagnosticsNonNegativeInt64(sessionMap["epoch"]),
		SessionRevision: revision,
		Phase:           normalizeDiagnosticEnum(stringFromAny(sessionMap["phase"]), diagnosticSessionPhases, "unknown"),
		Media:           normalizeDiagnosticEnum(stringFromAny(sessionMap["media"]), diagnosticSessionMedia, "unknown"),
		Execution:       normalizeDiagnosticEnum(stringFromAny(sessionMap["execution"]), diagnosticSessionExecution, "unknown"),
		Metrics:         diagnosticsMetricsFromAny(sessionMap["metrics"]),
	}
	var lastError *DiagnosticsErrorItem
	if raw, exists := sessionMap["lastError"]; exists && raw != nil {
		switch entry := raw.(type) {
		case map[string]any:
			code := sanitizeDiagnosticCode(stringFromAny(entry["ocuCode"]), 96)
			message := sanitizeDiagnosticMessage(stringFromAny(entry["message"]), 512)
			if code != "" || message != "" {
				lastError = &DiagnosticsErrorItem{OCUCode: code, Message: message}
			}
		case string:
			message := sanitizeDiagnosticMessage(entry, 512)
			if message != "" {
				lastError = &DiagnosticsErrorItem{Message: message}
			}
		}
	}
	return diagnosticsSessionParse{session: session, lastError: lastError}
}

func diagnosticsMetricsFromAny(value any) DiagnosticsMetrics {
	metricsMap, ok := value.(map[string]any)
	if !ok {
		return DiagnosticsMetrics{Clock: "unknown"}
	}
	clock := sanitizeDiagnosticIdentifier(stringFromAny(metricsMap["clock"]), 16)
	if clock == "" {
		clock = "unknown"
	}
	mediaMap, _ := metricsMap["media"].(map[string]any)
	actionsMap, _ := metricsMap["actions"].(map[string]any)
	return DiagnosticsMetrics{
		Clock: clock,
		Media: DiagnosticsMediaMetrics{
			FramesReceived:     diagnosticsNonNegativeInt64(mediaMap["framesReceived"]),
			FramesSuppressed:   diagnosticsNonNegativeInt64(mediaMap["framesSuppressed"]),
			CaptureToEncode:    diagnosticsLatencyStatsFromAny(mediaMap["captureToEncode"]),
			EncodeToGoReceive:  diagnosticsLatencyStatsFromAny(mediaMap["encodeToGoReceive"]),
			CaptureToGoReceive: diagnosticsLatencyStatsFromAny(mediaMap["captureToGoReceive"]),
		},
		Actions: DiagnosticsActionMetrics{
			ParseToDispatch: diagnosticsLatencyStatsFromAny(actionsMap["parseToDispatch"]),
		},
	}
}

func diagnosticsLatencyStatsFromAny(value any) DiagnosticsLatencyStats {
	statsMap, _ := value.(map[string]any)
	approximate, _ := statsMap["approximate"].(bool)
	return DiagnosticsLatencyStats{
		Count:       diagnosticsNonNegativeInt64(statsMap["count"]),
		MinMs:       diagnosticsNonNegativeFloat(statsMap["minMs"]),
		AvgMs:       diagnosticsNonNegativeFloat(statsMap["avgMs"]),
		P50Ms:       diagnosticsNonNegativeFloat(statsMap["p50Ms"]),
		P90Ms:       diagnosticsNonNegativeFloat(statsMap["p90Ms"]),
		P95Ms:       diagnosticsNonNegativeFloat(statsMap["p95Ms"]),
		P99Ms:       diagnosticsNonNegativeFloat(statsMap["p99Ms"]),
		MaxMs:       diagnosticsNonNegativeFloat(statsMap["maxMs"]),
		Approximate: approximate,
	}
}

func sanitizeDiagnosticsLimitations(in []Limitation) []Limitation {
	out := make([]Limitation, 0, len(in))
	for _, limitation := range in {
		code := sanitizeDiagnosticCode(limitation.Code, 96)
		message := sanitizeDiagnosticMessage(limitation.Message, 512)
		if code == "" && message == "" {
			continue
		}
		severity := normalizeDiagnosticEnum(limitation.Severity, diagnosticSeverities, "unknown")
		if code == "" {
			code = "unknown"
		}
		out = append(out, Limitation{Code: code, Severity: severity, Message: message})
	}
	return out
}

func normalizedCapability(capability Capability, fallbackReason string) Capability {
	rawStatus := strings.ToLower(strings.TrimSpace(capability.Status))
	if _, ok := diagnosticCapabilityStatuses[rawStatus]; !ok {
		return Capability{Status: "unavailable", Reason: fallbackReason}
	}
	if rawStatus == "available" {
		return Capability{Status: "available"}
	}
	reason := sanitizeDiagnosticIdentifier(capability.Reason, 64)
	if reason == "" {
		reason = fallbackReason
	}
	return Capability{Status: rawStatus, Reason: reason}
}

func normalizeDiagnosticEnum(value string, allowed map[string]struct{}, fallback string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if _, ok := allowed[normalized]; ok {
		return normalized
	}
	return fallback
}

func sanitizeOptionalID(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	sanitized := sanitizeDiagnosticIdentifier(*value, 128)
	if sanitized == "" {
		return nil
	}
	return &sanitized
}

func sanitizeRequiredIdentifier(value string, maxBytes int, fallback string) string {
	sanitized := sanitizeDiagnosticIdentifier(value, maxBytes)
	if sanitized == "" {
		return fallback
	}
	return sanitized
}

func sanitizeDiagnosticIdentifier(value string, maxBytes int) string {
	if value == "" {
		return ""
	}
	clean := redactDiagnosticText(value, maxBytes*4)
	if clean == "" {
		return ""
	}
	clean = truncateDiagnosticsText(clean, maxBytes)
	if !isDiagnosticIdentifier(clean) {
		return diagnosticRedacted
	}
	return clean
}

func isDiagnosticIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for index, r := range value {
		isLetter := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		if index == 0 && !(isLetter || isDigit) {
			return false
		}
		if isLetter || isDigit || r == '_' || r == '.' || r == '+' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func sanitizeProfile(value, fallback string) string {
	clean := strings.TrimSpace(value)
	if clean == "" {
		return fallback
	}
	if len(clean) > 128 || strings.HasPrefix(clean, "/") || strings.Contains(clean, "..") || strings.ContainsAny(clean, `\: `) {
		return fallback
	}
	for _, segment := range strings.Split(clean, "/") {
		if segment == "" || !isDiagnosticIdentifier(segment) {
			return fallback
		}
	}
	return clean
}

func sanitizeDiagnosticCode(value string, maxBytes int) string {
	if value == "" {
		return ""
	}
	clean := redactDiagnosticText(value, maxBytes*4)
	if clean == "" {
		return ""
	}
	clean = truncateDiagnosticsText(clean, maxBytes)
	if len(clean) > 0 && clean[0] != '/' && !strings.ContainsAny(clean, `\: `) && !strings.Contains(clean, "..") {
		valid := true
		for _, segment := range strings.Split(clean, "/") {
			if segment == "" || !isDiagnosticIdentifier(segment) {
				valid = false
				break
			}
		}
		if valid {
			return clean
		}
	}
	return diagnosticRedacted
}

func sanitizeDiagnosticMessage(value string, maxBytes int) string {
	clean := redactDiagnosticText(value, maxBytes)
	return clean
}

func redactDiagnosticText(value string, maxBytes int) string {
	if value == "" {
		return ""
	}
	if maxBytes > 0 && len(value) > maxBytes*8 {
		value = truncateDiagnosticsText(value, maxBytes*8)
	}
	clean := localstate.RedactText(value, 0)
	clean = redactDiagnosticPaths(clean)
	clean = reDiagSensitiveKV.ReplaceAllString(clean, "${1}="+diagnosticRedacted)
	if maxBytes > 0 {
		clean = truncateDiagnosticsText(clean, maxBytes)
	}
	return strings.TrimSpace(clean)
}

func redactDiagnosticPaths(value string) string {
	if value == "" {
		return value
	}
	value = reDiagEnvPath.ReplaceAllString(value, diagnosticRedacted)
	value = reDiagUNCPath.ReplaceAllString(value, diagnosticRedacted)
	value = reDiagWindowsPath.ReplaceAllString(value, diagnosticRedacted)
	value = reDiagTildePath.ReplaceAllString(value, diagnosticRedacted)
	value = reDiagPOSIXPath.ReplaceAllStringFunc(value, func(match string) string {
		if len(match) > 0 && (match[0] == ' ' || match[0] == '(' || match[0] == '[') {
			return string(match[0]) + diagnosticRedacted
		}
		return diagnosticRedacted
	})
	return value
}

func truncateDiagnosticsText(value string, maxBytes int) string {
	if maxBytes <= 0 || len(value) <= maxBytes {
		return value
	}
	var builder strings.Builder
	for _, r := range value {
		runeLen := len(string(r))
		if builder.Len()+runeLen > maxBytes {
			break
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

func stringFromAny(value any) string {
	text, _ := value.(string)
	return text
}

func diagnosticsNonNegativeInt64(value any) int64 {
	switch number := value.(type) {
	case int:
		return clampNonNegativeInt64(int64(number))
	case int8:
		return clampNonNegativeInt64(int64(number))
	case int16:
		return clampNonNegativeInt64(int64(number))
	case int32:
		return clampNonNegativeInt64(int64(number))
	case int64:
		return clampNonNegativeInt64(number)
	case uint:
		return clampNonNegativeUint64(uint64(number))
	case uint8:
		return clampNonNegativeUint64(uint64(number))
	case uint16:
		return clampNonNegativeUint64(uint64(number))
	case uint32:
		return clampNonNegativeUint64(uint64(number))
	case uint64:
		return clampNonNegativeUint64(number)
	case float64:
		return clampNonNegativeFloatToInt64(number)
	case float32:
		return clampNonNegativeFloatToInt64(float64(number))
	case json.Number:
		if parsed, err := number.Int64(); err == nil {
			return clampNonNegativeInt64(parsed)
		}
		if parsed, err := number.Float64(); err == nil {
			return clampNonNegativeFloatToInt64(parsed)
		}
	}
	return 0
}

func clampNonNegativeInt64(value int64) int64 {
	if value <= 0 {
		return 0
	}
	if value > maxDiagnosticInt64 {
		return maxDiagnosticInt64
	}
	return value
}

func clampNonNegativeUint64(value uint64) int64 {
	if value == 0 {
		return 0
	}
	if value > uint64(maxDiagnosticInt64) {
		return maxDiagnosticInt64
	}
	return int64(value)
}

func clampNonNegativeFloatToInt64(value float64) int64 {
	if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
		return 0
	}
	if value >= float64(maxDiagnosticInt64) {
		return maxDiagnosticInt64
	}
	return int64(value)
}

func diagnosticsNonNegativeFloat(value any) float64 {
	var parsed float64
	switch number := value.(type) {
	case float64:
		parsed = number
	case float32:
		parsed = float64(number)
	case int:
		parsed = float64(number)
	case int64:
		parsed = float64(number)
	case uint64:
		parsed = float64(number)
	case json.Number:
		value, err := number.Float64()
		if err != nil {
			return 0
		}
		parsed = value
	default:
		return 0
	}
	if math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed <= 0 {
		return 0
	}
	if parsed > float64(maxDiagnosticInt64) {
		return float64(maxDiagnosticInt64)
	}
	return parsed
}

func safeNonNegativeInt(value int) int {
	if value <= 0 {
		return 0
	}
	if int64(value) > maxDiagnosticInt64 {
		return int(maxDiagnosticInt64)
	}
	return value
}
