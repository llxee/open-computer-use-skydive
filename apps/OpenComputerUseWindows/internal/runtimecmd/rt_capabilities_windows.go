//go:build windows

package runtimecmd

import (
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const helperExecutableName = "ocu-native-helper.exe"

func helperExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), helperExecutableName), nil
}

func helperExecutablePresent() bool {
	path, err := helperExecutablePath()
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

func defaultEncoderParams() map[string]any {
	return map[string]any{
		"fpsMax":         int64(30),
		"maxLongEdge":    int64(1920),
		"bitrateKbpsMin": int64(4000),
		"bitrateKbpsMax": int64(6000),
		"gopSeconds":     int64(2),
		"bFrames":        false,
	}
}

func stringSliceFromAny(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if strings, ok2 := value.([]string); ok2 {
			out := make([]string, len(strings))
			copy(out, strings)
			return out
		}
		return []string{}
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func copyParamValue(raw map[string]any, key string, fallback any) any {
	if raw == nil {
		return fallback
	}
	value, ok := raw[key]
	if !ok {
		return fallback
	}
	switch fallback.(type) {
	case bool:
		if b, ok := value.(bool); ok {
			return b
		}
	default:
		switch v := value.(type) {
		case float64:
			return int64(v)
		case int64:
			return v
		case int:
			return int64(v)
		}
	}
	return fallback
}

func sanitizePrimaryMonitor(raw map[string]any) map[string]any {
	defaultReason := "helper_capabilities_unavailable"
	status := "unavailable"
	reason := defaultReason
	encoders := []string{}
	backends := []string{"wgc"}
	params := defaultEncoderParams()
	if raw != nil {
		if s, ok := raw["status"].(string); ok && (s == "available" || s == "degraded" || s == "unavailable") {
			status = s
		}
		if r, ok := raw["reason"].(string); ok {
			reason = r
		}
		if value, ok := raw["encoders"]; ok {
			encoders = stringSliceFromAny(value)
		}
		if value, ok := raw["captureBackends"]; ok {
			if parsed := stringSliceFromAny(value); len(parsed) > 0 {
				backends = parsed
			}
		}
		if rawParams, ok := raw["params"].(map[string]any); ok {
			rawParamsCopy := rawParams
			for key, fallback := range defaultEncoderParams() {
				params[key] = copyParamValue(rawParamsCopy, key, fallback)
			}
		}
	}
	out := map[string]any{
		"status":          status,
		"captureBackends": backends,
		"encoders":        encoders,
		"params":          params,
	}
	if reason != "" {
		out["reason"] = reason
	}
	return out
}

func helperPrimaryMonitor(helperCaps map[string]any) map[string]any {
	if helperCaps == nil {
		return nil
	}
	media, ok := helperCaps["media"].(map[string]any)
	if !ok {
		return nil
	}
	video, ok := media["video"].(map[string]any)
	if !ok {
		return nil
	}
	primary, ok := video["primaryMonitor"].(map[string]any)
	if !ok {
		return nil
	}
	return primary
}

type rtCapabilityFacts struct {
	helperCaps                map[string]any
	helperMissing             bool
	helperFailure             string // "helper/unavailable" or "helper/version_mismatch"
	uiAvailable               bool
	observeAvailable          bool
	overlayProtectionDegraded bool
}

// keyboardChordCapability reports the additive modifier-chord capability. It
// is distinct from (and never enables) the generic globalInput method.
func keyboardChordCapability(psAvailable bool) map[string]any {
	status := "available"
	reason := ""
	if !psAvailable {
		status = "unavailable"
		reason = "powershell_backend_unavailable"
	}
	out := map[string]any{
		"status":    status,
		"method":    "auto",
		"syntax":    "<modifier>+...+<baseKey>",
		"modifiers": []string{"ctrl", "alt", "shift", "win"},
		"modifierAliases": map[string]any{
			"control": "ctrl",
			"super":   "win",
			"cmd":     "win",
			"meta":    "win",
		},
		"canonicalModifierOrder": []string{"ctrl", "alt", "shift", "win"},
		"maxModifiers":           int64(4),
		"singleBaseKey":          true,
		"baseKeys": map[string]any{
			"singleChar": "a-z or 0-9 (case-insensitive)",
			"named": []string{
				"enter", "return", "tab", "escape", "esc", "backspace", "back_space",
				"delete", "del", "space", "left", "up", "right", "down", "home",
				"end", "page_up", "prior", "page_down", "next",
			},
			"function": "f1-f12",
			"keypad":   "kp_0-kp_9",
		},
		"requiresForegroundTarget":        true,
		"requiresVisibleResponsiveTarget": true,
		"requiresInteractiveDesktop":      true,
		"requiresUIPICompatibleIntegrity": true,
		"methodGlobalAllowed":             false,
		"limitations": []string{
			"requires_foreground_target",
			"requires_visible_responsive_target",
			"uipi_higher_integrity_refused",
			"global_hotkeys_may_intercept",
			"secure_attention_sequence_rejected",
			"protected_target_confirmation_required",
			"high_risk_chords_confirmation_required",
			"no_generic_global_input",
		},
	}
	if reason != "" {
		out["reason"] = reason
	}
	return out
}

func desktopMouseDisabledByEnv() bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv("OPEN_COMPUTER_USE_DESKTOP_MOUSE")))
	switch value {
	case "0", "false", "no", "off", "disabled":
		return true
	default:
		return false
	}
}

// desktopCapability reports the additive v0.2 desktop observation and
// desktopPoint click capability. It is independent from (and never enables)
// the generic globalInput method or any launch_app/shell path.
func desktopCapability(facts rtCapabilityFacts) map[string]any {
	obsStatus := "available"
	obsReason := ""
	if !facts.observeAvailable {
		obsStatus = "unavailable"
		obsReason = "powershell_backend_unavailable"
	}
	mouseStatus := "available"
	mouseReason := ""
	if !facts.observeAvailable {
		mouseStatus = "unavailable"
		mouseReason = "powershell_backend_unavailable"
	} else if desktopMouseDisabledByEnv() {
		mouseStatus = "unavailable"
		mouseReason = "desktop_mouse_disabled"
	}
	status := "available"
	if obsStatus != "available" || mouseStatus != "available" {
		status = "degraded"
		if obsStatus != "available" && mouseStatus != "available" {
			status = "unavailable"
		}
	}
	observation := map[string]any{
		"status":                     obsStatus,
		"scopes":                     []string{"window", "desktop", "auto"},
		"desktopScope":               true,
		"virtualScreen":              true,
		"foregroundWindow":           true,
		"windows":                    true,
		"taskbar":                    true,
		"startMenu":                  true,
		"elements":                   true,
		"namesSanitized":             true,
		"passwordValuesWithheld":     true,
		"maxWindows":                 int64(desktopCapWindows),
		"maxElements":                int64(desktopCapElements),
		"maxResponseBytes":           int64(MaxControlMessageBytes),
		"requiresInteractiveDesktop": true,
		"limitations": []string{
			"requires_default_interactive_desktop",
			"secure_desktop_refused",
			"shell_uwp_best_effort",
			"password_values_withheld",
		},
	}
	if obsReason != "" {
		observation["reason"] = obsReason
	}
	mouse := map[string]any{
		"status":                          mouseStatus,
		"targetKinds":                     []string{"desktopPoint", "desktopElement"},
		"buttons":                         []string{"left", "right", "middle"},
		"maxClickCount":                   int64(3),
		"pointerPath":                     "SendInput",
		"defaultWaitForWindowMs":          int64(rtproto.DefaultDesktopWaitForWindowMs),
		"maxWaitForWindowMs":              int64(rtproto.MaxDesktopWaitForWindowMs),
		"requiresForegroundTarget":        false,
		"requiresStableForeground":        true,
		"requiresHitTestMatch":            true,
		"requiresInteractiveDesktop":      true,
		"requiresUIPICompatibleIntegrity": true,
		"refusesElevatedTarget":           true,
		"refusesSecureDesktop":            true,
		"protectedTargetConfirmation":     true,
		"globalMethodAllowed":             false,
		"launchApp":                       false,
		"hover":                           true,
		"drag":                            true,
		"move":                            true,
		"maxMoveDurationMs":               int64(rtproto.MaxDesktopMoveDurationMs),
		"defaultHoverDurationMs":          int64(rtproto.DefaultDesktopHoverDurationMs),
		"defaultDragDurationMs":           int64(rtproto.DefaultDesktopDragDurationMs),
		"minMoveSpeedPxPerSec":            int64(rtproto.MinDesktopPointerSpeedPxPerSec),
		"maxMoveSpeedPxPerSec":            int64(rtproto.MaxDesktopPointerSpeedPxPerSec),
		"defaultMoveSpeedPxPerSec":        int64(rtproto.DefaultDesktopPointerSpeedPxPerSec),
		"dragDestinationMustBeObserved":   true,
		"limitations": []string{
			"requires_foreground_stability",
			"requires_hit_test_match",
			"uipi_higher_integrity_refused",
			"elevated_target_refused",
			"secure_desktop_refused",
			"protected_target_confirmation_required",
			"shell_uwp_best_effort",
			"no_generic_global_input",
			"not_launch_app",
		},
	}
	if mouseReason != "" {
		mouse["reason"] = mouseReason
	}
	out := map[string]any{
		"status":      status,
		"observation": observation,
		"mouse":       mouse,
	}
	if status != "available" {
		switch {
		case obsReason != "":
			out["reason"] = obsReason
		case mouseReason != "":
			out["reason"] = mouseReason
		}
	}
	return out
}

func buildRuntimeCapabilities(facts rtCapabilityFacts) map[string]any {
	primaryReason := "helper_not_started"
	primaryStatus := "unavailable"
	var primaryRaw map[string]any
	if facts.helperMissing {
		primaryReason = "helper_missing"
	} else if facts.helperFailure == "helper/version_mismatch" {
		primaryReason = "helper_version_mismatch"
	} else if facts.helperCaps != nil {
		primaryRaw = helperPrimaryMonitor(facts.helperCaps)
		if primaryRaw != nil {
			primaryReason = ""
		} else {
			primaryReason = "helper_capabilities_unavailable"
		}
	}
	var primary map[string]any
	if primaryRaw != nil {
		primary = sanitizePrimaryMonitor(primaryRaw)
		primaryStatus = primary["status"].(string)
	} else {
		primary = map[string]any{
			"status":          "unavailable",
			"reason":          primaryReason,
			"captureBackends": []string{"wgc"},
			"encoders":        []string{},
			"params":          defaultEncoderParams(),
		}
	}

	hostDialog := map[string]any{"status": "available"}
	if !facts.uiAvailable {
		hostDialog = map[string]any{"status": "unavailable", "reason": "ui_not_connected"}
	}
	observeCap := map[string]any{"status": "available", "scopes": []string{"window", "desktop", "auto"}}
	if !facts.observeAvailable {
		observeCap = map[string]any{"status": "unavailable", "reason": "powershell_backend_unavailable"}
	}

	limitations := []map[string]any{
		{"code": "primary_monitor_only", "severity": "info", "message": "MVP scope is primaryMonitor only; window and desktop capture are unsupported."},
		{"code": "no_physical_takeover", "severity": "info", "message": "No overlay or physical input takeover is implemented."},
		{"code": "global_input_disabled", "severity": "info", "message": "Realtime mode rejects every global input method and parameter."},
	}
	if facts.helperMissing {
		limitations = append([]map[string]any{{
			"code":     "helper_missing",
			"severity": "unavailable",
			"message":  "ocu-native-helper.exe is missing from the runtime directory.",
		}}, limitations...)
	} else if facts.helperFailure == "helper/version_mismatch" {
		limitations = append([]map[string]any{{
			"code":     "helper_version_mismatch",
			"severity": "unavailable",
			"message":  "The native helper protocol or version does not match this runtime.",
		}}, limitations...)
	} else if primaryStatus == "unavailable" && primaryReason == "not_interactive_session" {
		limitations = append([]map[string]any{{
			"code":     "not_interactive_session",
			"severity": "unavailable",
			"message":  "The runtime is not running in an interactive desktop session.",
		}}, limitations...)
	}
	if facts.overlayProtectionDegraded {
		limitations = append(limitations, map[string]any{
			"code":     "overlay_exclusion_degraded",
			"severity": "unavailable",
			"message":  "Overlay content protection failed; display frames are withheld until protection recovers.",
		})
	}

	return map[string]any{
		"specVersion":            ProtocolVersion,
		"maxControlMessageBytes": MaxControlMessageBytes,
		"media": map[string]any{
			"video": map[string]any{
				"primaryMonitor": primary,
				"window":         map[string]any{"status": "unavailable", "reason": "v0.1_primary_monitor_only"},
				"desktop":        map[string]any{"status": "unavailable", "reason": "v0.1_primary_monitor_only"},
				"audio":          map[string]any{"status": "unavailable", "reason": "phase6_not_implemented"},
			},
		},
		"observe": observeCap,
		"actions": map[string]any{
			"stream":         map[string]any{"status": "available"},
			"supportedTypes": []string{"click", "hover", "drag", "move", "type_text", "press_key", "set_value", "scroll", "wait"},
			"wait":           map[string]any{"duration": true, "conditions": false},
			"globalInput":    map[string]any{"status": "unavailable", "reason": "global_input_disabled"},
			"keyboard": map[string]any{
				"chords": keyboardChordCapability(facts.observeAvailable),
			},
		},
		"safety": map[string]any{
			"confirmation":     map[string]any{"hostDialog": cloneMap(hostDialog)},
			"captureConsent":   map[string]any{"hostDialog": cloneMap(hostDialog)},
			"protectedTargets": map[string]any{"status": "available"},
			"windowsHello":     map[string]any{"status": "unavailable"},
			"policyHook":       map[string]any{"status": "unavailable"},
		},
		"transport": map[string]any{
			"control":   map[string]any{"status": "available", "label": "ocu.control"},
			"events":    map[string]any{"status": "unavailable"},
			"blob":      map[string]any{"status": "unavailable"},
			"reconnect": map[string]any{"status": "unavailable"},
		},
		"overlay":           map[string]any{"status": "unavailable"},
		"takeover":          map[string]any{"status": "unavailable"},
		"toolsOverRealtime": map[string]any{"status": "unavailable", "reason": "v0.1_no_realtime_tools"},
		"desktop":           desktopCapability(facts),
		"limitations":       limitations,
	}
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// staticCapabilities is the static capability object used by process
// status probing when no live runtime state is available. It truthfully
// reports what the code implements, without claiming helper handshake or a
// connected UI pipe.
// runtimeCapabilitiesForVersion returns the v0.1 capability shape unchanged
// and an additive v0.2 extension view for clients that negotiated 0.2. The
// v0.2 extension overlay policy is dynamic and clones capability maps/slices
// so shared static data is never mutated.
func (s *pipeServer) runtimeCapabilitiesForVersion(version string) map[string]any {
	if version != rtproto.SpecVersionV2 {
		return s.runtimeCapabilities()
	}
	policy := s.currentThinkingSummaryPolicy()
	base := s.runtimeCapabilities()
	base["specVersion"] = rtproto.SpecVersionV2
	ext := cloneAnyMap(rtproto.ExtensionCapabilities())
	overlayCaps, ok := ext["overlay"].(map[string]any)
	if !ok {
		overlayCaps = map[string]any{}
	} else {
		overlayCaps = cloneAnyMap(overlayCaps)
	}
	overlayCaps["thinkingSummaryPolicy"] = policy
	ext["overlay"] = overlayCaps

	staticLimitations, _ := ext["limitations"].([]map[string]any)
	limitations := make([]map[string]any, 0, len(staticLimitations)+1)
	for _, limitation := range staticLimitations {
		limitations = append(limitations, cloneAnyMap(limitation))
	}
	if policy == thinkingSummaryOff {
		limitations = append(limitations, map[string]any{
			"code":     thinkingSummaryUnavailableCode,
			"severity": "info",
			"message":  thinkingSummaryUnavailableMessage,
		})
	}
	ext["limitations"] = limitations
	base["extensions"] = ext
	return base
}

func probeCapabilities() map[string]any {
	return buildRuntimeCapabilities(rtCapabilityFacts{
		helperMissing:    !helperExecutablePresent(),
		observeAvailable: runtime.GOOS == "windows" && psEngine != nil,
	})
}
