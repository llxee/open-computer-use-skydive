package rtproto

import "github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtmedia"

// Protocol version and profile constants.
const (
	// SpecVersionV1 is the frozen v0.1 specification version. It remains
	// negotiated and preserved as-is.
	SpecVersionV1 = "0.1"
	// SpecVersionV2 is the additive v0.2 contract version scaffolded here.
	SpecVersionV2 = "0.2"
	// Profile is the realtime profile identifier shared by v0.1 and additive
	// v0.2 capabilities.
	Profile = "io.opencomputeruse/realtime/v1"
	// NativeInputProfile is negotiated separately; the frozen profile keeps
	// its original action vocabulary when the extension is absent.
	NativeInputProfile = "io.opencomputeruse/skydive-native-input/v1"

	// MaxControlMessageBytes is the v0.2 control-message byte budget declared
	// in the additive capability document.
	MaxControlMessageBytes = 65536

	// MaxObservationTextBytes bounds the additive v0.2 observe text rendering
	// of visible control names and non-password values.
	MaxObservationTextBytes = 12288

	// MaxImageFrameBytes bounds one image-tap wire frame (fixed 88-byte header
	// plus JPEG payload). images.pull returns direct base64 frames that must
	// also fit the control-message budget.
	MaxImageFrameBytes = 1 << 20

	// Bounds for additive desktopPoint click window discovery waits and
	// desktop hover/drag duration.
	DefaultDesktopWaitForWindowMs      = 5000
	MaxDesktopWaitForWindowMs          = 15000
	MaxDesktopMoveDurationMs           = 5000
	DefaultDesktopHoverDurationMs      = 300
	DefaultDesktopDragDurationMs       = 400
	MinDesktopPointerSpeedPxPerSec     = 50
	MaxDesktopPointerSpeedPxPerSec     = 20000
	DefaultDesktopPointerSpeedPxPerSec = 1200

	// Bounds for the additive overlay agent cursor and annotation surfaces.
	MaxAgentCursorDurationMs     = 5000
	DefaultAgentCursorDurationMs = 300
	MaxOverlayAnnotationGraphics = 8

	// Bounds for the additive agent batch-actions contract. The batch is
	// executed by the host/agent backend as a sequence of existing single
	// runtime actions against one observation snapshot; fail-fast and
	// per-step consent/unknown-delivery rules are unchanged.
	MaxBatchSteps     = 8
	MaxBatchTextBytes = 16384
	MaxBatchWaitMs    = 60000
	MaxBatchTimeoutMs = 120000
)

// NegotiateVersion selects an exact supported specification version. Only
// "0.1" and "0.2" are accepted; empty, whitespace-padded, partial or unknown
// versions are rejected without fallback guessing. v0.1 is preserved as-is.
func NegotiateVersion(requested string) (negotiated string, ok bool) {
	switch requested {
	case SpecVersionV1:
		return SpecVersionV1, true
	case SpecVersionV2:
		return SpecVersionV2, true
	default:
		return "", false
	}
}

// ExtensionCapabilities returns a fresh, deterministic, JSON-serializable
// additive v0.2 capability document. It contains primitive values only and
// never exposes shared mutable state between calls.
//
// The document is contract scaffolding: limitations explicitly record remaining gaps
// in real-device overlay pixel exclusion.
func ExtensionCapabilities() map[string]any {
	return map[string]any{
		"specVersion":            SpecVersionV2,
		"maxControlMessageBytes": MaxControlMessageBytes,
		"media": map[string]any{
			"config":     mediaConfigCapabilities(),
			"videoInput": videoInputCapabilities(),
			"images": map[string]any{
				"pull": imagePullCapabilities(),
				"tap":  imageTapCapabilities(),
			},
		},
		"observation": map[string]any{
			"text":                   true,
			"maxTextBytes":           MaxObservationTextBytes,
			"passwordValuesWithheld": true,
			"compactElements":        true,
			"compactElementActions":  true,
		},
		"overlay": map[string]any{
			"status":             true,
			"statusPhases":       []string{"waiting_ft", "thinking", "designing_action"},
			"thinkingSummary":    true,
			"message":            true,
			"graphics":           true,
			"userReply":          true,
			"maxTextRunes":       500,
			"maxGraphics":        8,
			"messageId":          true,
			"messageRevision":    true,
			"messageIdempotency": true,
			"thinkingSummaryControl": map[string]any{
				"default":   "auto",
				"values":    []string{"auto", "off"},
				"scope":     "runtime",
				"persisted": false,
			},
			"maxMessageIdChars":      64,
			"maxMessageRevision":     1000000,
			"maxIdempotencyKeyChars": 64,
			"maxTrackedMessages":     32,
			"maxMessagesPerTurn":     8,
			"defaultTtlMs":           8000,
			"minTtlMs":               500,
			"maxTtlMs":               60000,
			"requiresUiConnection":   true,
			"agentCursor": map[string]any{
				"status":            "available",
				"maxDurationMs":     MaxAgentCursorDurationMs,
				"defaultDurationMs": DefaultAgentCursorDurationMs,
			},
			"annotation": map[string]any{
				"status":      "available",
				"maxGraphics": MaxOverlayAnnotationGraphics,
			},
			"stopChrome": map[string]any{
				"status":          "available",
				"requiresCapture": true,
			},
		},
		"desktop":  desktopExtensionCapabilities(),
		"agent":    agentExtensionCapabilities(),
		"realtime": realtimeExtensionCapabilities(),
		"ui": map[string]any{
			"requestClosed": true,
		},
		"limitations": []map[string]any{
			{
				"code":     "overlay_exclusion_unverified",
				"severity": "degraded",
				"message":  "Own overlay exclusion for helper WGC image tap is pixel-verified on the primary display for every implemented Electron surface (capture indicator, status card, LLM status/message/reply overlays, agent cursor, annotation, stop pill) with zero region diff in real WGC image-tap sampling. Remaining unverified aspects: fail-closed protection failure paths are unit-tested only, multi-monitor/mixed-DPI exclusion is out of scope, and native consent/confirm dialogs are shown while capture is paused.",
			},
			{
				"code":     "desktop_shell_uwp_best_effort",
				"severity": "degraded",
				"message":  "Taskbar, Start menu and UWP/shell surfaces are observed and hit-tested best-effort; elevated/UIPI targets and secure desktops are refused and protected targets require native confirmation.",
			},
		},
	}
}

func desktopExtensionCapabilities() map[string]any {
	return map[string]any{
		"status": "available",
		"observation": map[string]any{
			"scope":                  "desktop",
			"autoScope":              true,
			"virtualScreen":          true,
			"windows":                true,
			"foregroundWindow":       true,
			"taskbar":                true,
			"startMenu":              true,
			"elements":               true,
			"passwordValuesWithheld": true,
			"maxResponseBytes":       MaxControlMessageBytes,
		},
		"mouse": map[string]any{
			"status":                          "available",
			"targetKinds":                     []string{"desktopPoint", "desktopElement"},
			"buttons":                         []string{"left", "right", "middle"},
			"maxClickCount":                   3,
			"defaultWaitForWindowMs":          DefaultDesktopWaitForWindowMs,
			"maxWaitForWindowMs":              MaxDesktopWaitForWindowMs,
			"pointerPath":                     "SendInput",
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
			"maxMoveDurationMs":               MaxDesktopMoveDurationMs,
			"defaultHoverDurationMs":          DefaultDesktopHoverDurationMs,
			"defaultDragDurationMs":           DefaultDesktopDragDurationMs,
			"minMoveSpeedPxPerSec":            MinDesktopPointerSpeedPxPerSec,
			"maxMoveSpeedPxPerSec":            MaxDesktopPointerSpeedPxPerSec,
			"defaultMoveSpeedPxPerSec":        DefaultDesktopPointerSpeedPxPerSec,
			"dragDestinationMustBeObserved":   true,
		},
	}
}

func agentExtensionCapabilities() map[string]any {
	return map[string]any{
		"batchActions": map[string]any{
			"status":                 "available",
			"transport":              "sequential_actions_append",
			"maxBatchSteps":          MaxBatchSteps,
			"maxBatchTextBytes":      MaxBatchTextBytes,
			"maxBatchWaitMs":         MaxBatchWaitMs,
			"maxBatchTimeoutMs":      MaxBatchTimeoutMs,
			"timeoutScope":           "step_boundaries",
			"sharedSnapshotRequired": true,
			"failFast":               true,
			"perStepConsent":         true,
			"partialNoRollback":      true,
		},
	}
}

func realtimeExtensionCapabilities() map[string]any {
	return map[string]any{
		"status":      "degraded",
		"reason":      "not_configured",
		"transport":   "ws",
		"providers":   []string{"moss-live", "gemini"},
		"audioInput":  false,
		"audioOutput": false,
		"videoInput": map[string]any{
			"status":                 "degraded",
			"reason":                 "host_wiring_not_implemented",
			"codecs":                 []string{"h264_annexb", "jpeg"},
			"maxFps":                 10,
			"streamingInput":         true,
			"duplex":                 false,
			"memoryOnly":             true,
			"notForActionValidation": true,
		},
		"tools": map[string]any{
			"delegate": true,
			"status":   true,
			"stop":     true,
			"async":    true,
			"names":    []string{"ocu_run_task", "ocu_get_status", "ocu_stop"},
		},
		"maxSessionMinutes": 60,
		"limitations": []string{
			"audio_unavailable",
			"host_wiring_not_implemented",
			"real_provider_unverified",
			"screen_upload_cloud",
		},
	}
}

func mediaConfigCapabilities() map[string]any {
	return map[string]any{
		"scalePercent": map[string]any{
			"min":     rtmedia.MinScalePercent,
			"max":     rtmedia.MaxScalePercent,
			"step":    rtmedia.ScalePercentStep,
			"default": rtmedia.DefaultScalePercent,
		},
		"maxFps": map[string]any{
			"min":     rtmedia.MinFPS,
			"max":     rtmedia.MaxFPS,
			"default": rtmedia.DefaultMaxFPS,
		},
		"buffer": map[string]any{
			"bufferMinFps": map[string]any{
				"min":     rtmedia.MinFPS,
				"max":     rtmedia.MaxFPS,
				"default": rtmedia.DefaultBufferMinFps,
			},
			"maxBufferImages": map[string]any{
				"min":     1,
				"default": rtmedia.DefaultMaxBufferImages,
			},
			"maxBufferBytes": map[string]any{
				"min":     1,
				"default": rtmedia.DefaultMaxBufferBytes,
			},
			"maxFrameAgeMs": map[string]any{
				"min":     0,
				"default": rtmedia.DefaultMaxFrameAgeMs,
			},
			"historyWindowMs": map[string]any{
				"min":     0,
				"max":     rtmedia.MaxHistoryWindowMs,
				"default": rtmedia.DefaultHistoryWindowMs,
			},
		},
	}
}

func imagePullCapabilities() map[string]any {
	return map[string]any{
		"kinds": []string{
			string(rtmedia.PullKindLatest),
			string(rtmedia.PullKindLastN),
			string(rtmedia.PullKindSince),
			string(rtmedia.PullKindWindow),
		},
		"formats": []string{
			string(rtmedia.FormatJPEG),
			string(rtmedia.FormatPNG),
		},
		"transport":                 "direct_base64_frames",
		"chunkedResourceSupported":  true,
		"chunkedResourceMethod":     "images.chunk",
		"chunkedResourceChunkBytes": ImageResourceChunkBytes,
		"maxFrameBytes":             MaxImageFrameBytes,
		"controlMessageBudgetBytes": MaxControlMessageBytes,
		"memoryOnly":                true,
		"window": map[string]any{
			"status":                    "available",
			"timeBasis":                 "newest_buffered_frame_captured_at",
			"defaultWindowMs":           rtmedia.DefaultHistoryWindowMs,
			"minWindowMs":               rtmedia.MinHistoryWindowMs,
			"maxWindowMs":               rtmedia.MaxHistoryWindowMs,
			"defaultMaxFrames":          rtmedia.DefaultWindowFrames,
			"maxFrames":                 rtmedia.MaxWindowFrames,
			"endOffsetSupported":        true,
			"memoryOnly":                true,
			"notForActionValidation":    true,
			"zeroFrameDegradedMetadata": true,
			"degradedReasons": []string{
				"history_shorter_than_requested",
				"history_disabled",
				"history_empty",
				"no_frames_in_window",
				"frames_omitted_for_max_frames",
				"frames_omitted_for_max_bytes",
				"frames_omitted_for_control_budget",
				"history_stale_geometry",
				"invalid_window_request",
			},
		},
	}
}

func videoInputCapabilities() map[string]any {
	return map[string]any{
		"status":                 "degraded",
		"reason":                 "half_duplex_host_orchestrated",
		"orchestration":          "host",
		"modes":                  []string{"pull", "push"},
		"formats":                []string{string(rtmedia.FormatJPEG), string(rtmedia.FormatPNG)},
		"maxFrameBytes":          MaxImageFrameBytes,
		"maxFramesPerRequest":    rtmedia.MaxWindowFrames,
		"historyWindowMs":        rtmedia.DefaultHistoryWindowMs,
		"streamingInput":         false,
		"duplex":                 false,
		"memoryOnly":             true,
		"notForActionValidation": true,
		"frameTokenAccounting": map[string]any{
			"kind":  "provider_defined",
			"known": false,
		},
	}
}

func imageTapCapabilities() map[string]any {
	return map[string]any{
		"status":                     "available",
		"scope":                      "primaryMonitor",
		"format":                     string(rtmedia.FormatJPEG),
		"encoder":                    "wic",
		"maxImageBytes":              MaxImageFrameBytes,
		"qualityMin":                 rtmedia.MinJPEGQuality,
		"qualityMax":                 rtmedia.MaxJPEGQuality,
		"qualityDefault":             rtmedia.DefaultJPEGQuality,
		"bufferMinFpsMin":            rtmedia.MinFPS,
		"bufferMinFpsMax":            rtmedia.MaxFPS,
		"overlayExclusion":           "partial",
		"overlayProtectionGate":      true,
		"requiresHelperAvailability": true,
	}
}
