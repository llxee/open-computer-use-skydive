package input

import (
	"strconv"
	"strings"
	"sync"
)

// Hotkey and capability constants from 04-input-takeover.md §2.2 and §2.4.
const (
	// DefaultStopHotkey is the default global stop hotkey combination.
	DefaultStopHotkey = "Ctrl+Alt+Shift+Esc"

	ReasonHotkeyConflict    = "hotkey_conflict"
	ReasonHotkeyUnavailable = "hotkey_unavailable"
	ReasonHotkeyInvalid     = "hotkey_invalid"
	ReasonNotRegistered     = "not_registered"
	ReasonDisabled          = "disabled"
	ReasonMonitorLimited    = "input_monitor_limited"

	LimitationElevatedForegroundLimited = "elevated_foreground_limited"
	LimitationSecureDesktopLimited      = "secure_desktop_limited"
)

// CapabilityStatus is the honest availability status of a takeover capability.
type CapabilityStatus string

const (
	CapabilityAvailable   CapabilityStatus = "available"
	CapabilityDegraded    CapabilityStatus = "degraded"
	CapabilityUnavailable CapabilityStatus = "unavailable"
)

// Capability reports the status, reasons and known limitations of one
// takeover.* capability.
type Capability struct {
	Status      CapabilityStatus `json:"status"`
	Reasons     []string         `json:"reasons,omitempty"`
	Limitations []string         `json:"limitations,omitempty"`
}

// TakeoverCapabilities groups the takeover.* capability statuses.
type TakeoverCapabilities struct {
	PhysicalInput Capability `json:"takeover.physicalInput"`
	StopHotkey    Capability `json:"takeover.stopHotkey"`
	DoubleEsc     Capability `json:"takeover.doubleEsc"`
	StopPill      Capability `json:"takeover.stopPill"`
}

// HotkeyConfig configures stop entries. Zero values are meaningful defaults:
// empty StopHotkey selects DefaultStopHotkey, non-positive DoubleEscWindowMs
// selects DefaultDoubleEscWindowMs, and double-Esc / stop pill are enabled
// unless explicitly disabled.
type HotkeyConfig struct {
	StopHotkey        string `json:"stopHotkey,omitempty"`
	DoubleEscDisabled bool   `json:"doubleEscDisabled,omitempty"`
	DoubleEscWindowMs int    `json:"doubleEscWindowMs,omitempty"`
	StopPillDisabled  bool   `json:"stopPillDisabled,omitempty"`
}

// DefaultHotkeyConfig returns the documented default configuration.
func DefaultHotkeyConfig() HotkeyConfig {
	return HotkeyConfig{
		StopHotkey:        DefaultStopHotkey,
		DoubleEscWindowMs: DefaultDoubleEscWindowMs,
	}
}

// HotkeyRegistrationResult is the helper-reported result of attempting to
// register the stop hotkey. Conflict/Unavailable are policy inputs, not Go
// errors: the manager degrades capabilities without throwing.
type HotkeyRegistrationResult struct {
	Hotkey      string `json:"hotkey,omitempty"`
	Conflict    bool   `json:"conflict,omitempty"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// HotkeySnapshot is a point-in-time snapshot of stop-entry policy and
// takeover.* capabilities.
type HotkeySnapshot struct {
	StopHotkey           string               `json:"stopHotkey"`
	StopHotkeyRegistered bool                 `json:"stopHotkeyRegistered"`
	StopHotkeyConflict   bool                 `json:"stopHotkeyConflict"`
	DoubleEscEnabled     bool                 `json:"doubleEscEnabled"`
	DoubleEscWindowMs    int                  `json:"doubleEscWindowMs"`
	StopPillEnabled      bool                 `json:"stopPillEnabled"`
	StopPillVisible      bool                 `json:"stopPillVisible"`
	Capabilities         TakeoverCapabilities `json:"capabilities"`
}

// CanonicalizeHotkey validates and canonicalizes a hotkey combination such as
// "shift+ctrl+esc" -> "Ctrl+Shift+Esc". An empty string selects
// DefaultStopHotkey. A valid global stop hotkey requires at least one modifier
// and exactly one key.
func CanonicalizeHotkey(combo string) (string, bool) {
	return canonicalizeStopHotkey(combo)
}

func canonicalizeStopHotkey(combo string) (string, bool) {
	trimmed := strings.TrimSpace(combo)
	if trimmed == "" {
		return DefaultStopHotkey, true
	}
	parts := strings.Split(trimmed, "+")
	mods := map[string]bool{}
	key := ""
	for _, part := range parts {
		tok := strings.TrimSpace(part)
		if tok == "" {
			return trimmed, false
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control":
			if mods["Ctrl"] {
				return trimmed, false
			}
			mods["Ctrl"] = true
		case "alt":
			if mods["Alt"] {
				return trimmed, false
			}
			mods["Alt"] = true
		case "shift":
			if mods["Shift"] {
				return trimmed, false
			}
			mods["Shift"] = true
		case "win", "windows", "super", "meta":
			if mods["Win"] {
				return trimmed, false
			}
			mods["Win"] = true
		default:
			if key != "" {
				return trimmed, false
			}
			canonical, ok := canonicalHotkeyKey(tok)
			if !ok {
				return trimmed, false
			}
			key = canonical
		}
	}
	if key == "" || len(mods) == 0 {
		return trimmed, false
	}
	ordered := make([]string, 0, len(mods)+1)
	for _, mod := range []string{"Ctrl", "Alt", "Shift", "Win"} {
		if mods[mod] {
			ordered = append(ordered, mod)
		}
	}
	ordered = append(ordered, key)
	return strings.Join(ordered, "+"), true
}

func canonicalHotkeyKey(tok string) (string, bool) {
	lower := strings.ToLower(tok)
	switch lower {
	case "esc", "escape":
		return "Esc", true
	case "tab":
		return "Tab", true
	case "space":
		return "Space", true
	case "enter", "return":
		return "Enter", true
	case "backspace":
		return "Backspace", true
	case "delete", "del":
		return "Delete", true
	case "insert", "ins":
		return "Insert", true
	case "home":
		return "Home", true
	case "end":
		return "End", true
	case "pageup", "pgup":
		return "PageUp", true
	case "pagedown", "pgdn":
		return "PageDown", true
	case "up", "arrowup":
		return "Up", true
	case "down", "arrowdown":
		return "Down", true
	case "left", "arrowleft":
		return "Left", true
	case "right", "arrowright":
		return "Right", true
	case "printscreen", "prtsc":
		return "PrintScreen", true
	case "pause":
		return "Pause", true
	}
	if len(lower) == 1 {
		ch := lower[0]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			return strings.ToUpper(lower), true
		}
	}
	if len(lower) >= 2 && lower[0] == 'f' {
		if n, err := strconv.Atoi(lower[1:]); err == nil && n >= 1 && n <= 24 {
			return "F" + strconv.Itoa(n), true
		}
	}
	return "", false
}

type resolvedHotkeyConfig struct {
	stopHotkey        string
	stopHotkeyValid   bool
	doubleEscEnabled  bool
	doubleEscWindowMs int
	stopPillEnabled   bool
}

func resolveHotkeyConfig(cfg HotkeyConfig) resolvedHotkeyConfig {
	hotkey, valid := canonicalizeStopHotkey(cfg.StopHotkey)
	windowMs := cfg.DoubleEscWindowMs
	if windowMs <= 0 {
		windowMs = DefaultDoubleEscWindowMs
	}
	return resolvedHotkeyConfig{
		stopHotkey:        hotkey,
		stopHotkeyValid:   valid,
		doubleEscEnabled:  !cfg.DoubleEscDisabled,
		doubleEscWindowMs: windowMs,
		stopPillEnabled:   !cfg.StopPillDisabled,
	}
}

// HotkeyManager is a pure policy manager for stop entries and takeover.*
// capabilities. It performs no OS registration and never panics or throws on
// conflicts: callers feed helper outcomes into ApplyStopHotkeyRegistration and
// read honest capability statuses from Snapshot. It is safe for concurrent use.
type HotkeyManager struct {
	mu             sync.Mutex
	cfg            resolvedHotkeyConfig
	stopRegistered bool
	stopConflict   bool
	stopReason     string
	pillVisible    bool
	physical       Capability
}

// NewHotkeyManager creates a manager from cfg (zero values select defaults).
func NewHotkeyManager(cfg HotkeyConfig) *HotkeyManager {
	resolved := resolveHotkeyConfig(cfg)
	reason := ReasonNotRegistered
	if !resolved.stopHotkeyValid {
		reason = ReasonHotkeyInvalid
	}
	return &HotkeyManager{
		cfg:        resolved,
		stopReason: reason,
		physical: Capability{
			Status:      CapabilityAvailable,
			Limitations: defaultPhysicalLimitations(),
		},
	}
}

// Config returns the effective configuration with defaults/normalization
// applied. For an invalid StopHotkey the trimmed raw value is preserved along
// with the hotkey_invalid capability status.
func (m *HotkeyManager) Config() HotkeyConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return HotkeyConfig{
		StopHotkey:        m.cfg.stopHotkey,
		DoubleEscDisabled: !m.cfg.doubleEscEnabled,
		DoubleEscWindowMs: m.cfg.doubleEscWindowMs,
		StopPillDisabled:  !m.cfg.stopPillEnabled,
	}
}

// SetConfig reconfigures stop entries. It never fails. Changing the stop
// hotkey resets its registration state to not_registered (or hotkey_invalid);
// reconfiguring unrelated fields preserves a successful registration. Disabling
// the stop pill hides it.
func (m *HotkeyManager) SetConfig(cfg HotkeyConfig) HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	next := resolveHotkeyConfig(cfg)
	prev := m.cfg
	m.cfg = next

	if next.stopHotkey != prev.stopHotkey || next.stopHotkeyValid != prev.stopHotkeyValid {
		m.stopRegistered = false
		m.stopConflict = false
		if next.stopHotkeyValid {
			m.stopReason = ReasonNotRegistered
		} else {
			m.stopReason = ReasonHotkeyInvalid
		}
	}
	if !next.stopHotkeyValid {
		m.stopRegistered = false
		m.stopConflict = false
		m.stopReason = ReasonHotkeyInvalid
	}
	if !next.stopPillEnabled {
		m.pillVisible = false
	}
	return m.snapshotLocked()
}

// ApplyStopHotkeyRegistration applies a helper-reported registration outcome
// for the currently configured stop hotkey. Conflicts degrade
// takeover.stopHotkey with reason hotkey_conflict (double-Esc and stop pill
// remain available); unavailable marks it unavailable. Neither case throws.
func (m *HotkeyManager) ApplyStopHotkeyRegistration(result HotkeyRegistrationResult) HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.cfg.stopHotkeyValid {
		m.stopRegistered = false
		m.stopConflict = false
		m.stopReason = ReasonHotkeyInvalid
		return m.snapshotLocked()
	}
	switch {
	case result.Conflict:
		m.stopRegistered = false
		m.stopConflict = true
		m.stopReason = result.Reason
		if m.stopReason == "" {
			m.stopReason = ReasonHotkeyConflict
		}
	case result.Unavailable:
		m.stopRegistered = false
		m.stopConflict = false
		m.stopReason = result.Reason
		if m.stopReason == "" {
			m.stopReason = ReasonHotkeyUnavailable
		}
	default:
		m.stopRegistered = true
		m.stopConflict = false
		m.stopReason = ""
	}
	return m.snapshotLocked()
}

// ReportStopHotkeyConflict is a convenience wrapper reporting a hotkey
// conflict (default reason hotkey_conflict) without throwing.
func (m *HotkeyManager) ReportStopHotkeyConflict(reason string) HotkeySnapshot {
	return m.ApplyStopHotkeyRegistration(HotkeyRegistrationResult{Conflict: true, Reason: reason})
}

// ReportStopHotkeyRegistered is a convenience wrapper reporting successful
// registration of the configured stop hotkey.
func (m *HotkeyManager) ReportStopHotkeyRegistered() HotkeySnapshot {
	return m.ApplyStopHotkeyRegistration(HotkeyRegistrationResult{})
}

// ReportStopHotkeyUnavailable is a convenience wrapper reporting that the
// stop hotkey is unavailable for a non-conflict reason (for example a secure
// desktop).
func (m *HotkeyManager) ReportStopHotkeyUnavailable(reason string) HotkeySnapshot {
	return m.ApplyStopHotkeyRegistration(HotkeyRegistrationResult{Unavailable: true, Reason: reason})
}

// SetDoubleEsc enables or disables the double-Esc stop entry and sets its
// window. A non-positive window selects DefaultDoubleEscWindowMs.
func (m *HotkeyManager) SetDoubleEsc(enabled bool, windowMs int) HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if windowMs <= 0 {
		windowMs = DefaultDoubleEscWindowMs
	}
	m.cfg.doubleEscEnabled = enabled
	m.cfg.doubleEscWindowMs = windowMs
	return m.snapshotLocked()
}

// ShowStopPill marks the stop pill chrome window visible. If the stop pill is
// disabled the call is a no-op (snapshot remains not visible and the
// capability reports unavailable/disabled).
func (m *HotkeyManager) ShowStopPill() HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.stopPillEnabled {
		m.pillVisible = true
	} else {
		m.pillVisible = false
	}
	return m.snapshotLocked()
}

// HideStopPill marks the stop pill chrome window hidden.
func (m *HotkeyManager) HideStopPill() HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pillVisible = false
	return m.snapshotLocked()
}

// ReportMonitorLimited records that physical input monitoring is degraded for
// a reason such as elevated_foreground_limited or secure_desktop_limited
// (input.monitor.limited). It never throws; known default limitations stay
// listed.
func (m *HotkeyManager) ReportMonitorLimited(reason string) HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reason == "" {
		reason = ReasonMonitorLimited
	}
	m.physical.Status = CapabilityDegraded
	m.physical.Reasons = appendUniqueString(m.physical.Reasons, reason)
	if len(m.physical.Limitations) == 0 {
		m.physical.Limitations = defaultPhysicalLimitations()
	}
	return m.snapshotLocked()
}

// ReportMonitorAvailable restores the physical input capability to available
// with the documented default limitations and no reasons.
func (m *HotkeyManager) ReportMonitorAvailable() HotkeySnapshot {
	return m.SetPhysicalInputStatus(CapabilityAvailable, "")
}

// SetPhysicalInputStatus sets takeover.physicalInput to the requested status
// with the given reason. An available status resets reasons and restores the
// documented default limitations; degraded/unavailable keep existing
// limitations and set the reason (unknown statuses become unavailable with
// reason input_monitor_limited rather than throwing).
func (m *HotkeyManager) SetPhysicalInputStatus(status CapabilityStatus, reason string) HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch status {
	case CapabilityAvailable:
		m.physical = Capability{
			Status:      CapabilityAvailable,
			Limitations: defaultPhysicalLimitations(),
		}
	case CapabilityDegraded, CapabilityUnavailable:
		m.physical.Status = status
		m.physical.Reasons = nil
		if reason != "" {
			m.physical.Reasons = []string{reason}
		}
		if len(m.physical.Limitations) == 0 {
			m.physical.Limitations = defaultPhysicalLimitations()
		}
	default:
		m.physical.Status = CapabilityUnavailable
		if reason == "" {
			reason = ReasonMonitorLimited
		}
		m.physical.Reasons = []string{reason}
		if len(m.physical.Limitations) == 0 {
			m.physical.Limitations = defaultPhysicalLimitations()
		}
	}
	return m.snapshotLocked()
}

// Snapshot returns a deep-copied point-in-time snapshot.
func (m *HotkeyManager) Snapshot() HotkeySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *HotkeyManager) snapshotLocked() HotkeySnapshot {
	snap := HotkeySnapshot{
		StopHotkey:           m.cfg.stopHotkey,
		StopHotkeyRegistered: m.stopRegistered,
		StopHotkeyConflict:   m.stopConflict,
		DoubleEscEnabled:     m.cfg.doubleEscEnabled,
		DoubleEscWindowMs:    m.cfg.doubleEscWindowMs,
		StopPillEnabled:      m.cfg.stopPillEnabled,
		StopPillVisible:      m.pillVisible,
		Capabilities: TakeoverCapabilities{
			PhysicalInput: cloneCapability(m.physical),
		},
	}

	switch {
	case !m.cfg.stopHotkeyValid:
		snap.Capabilities.StopHotkey = Capability{
			Status:  CapabilityUnavailable,
			Reasons: []string{ReasonHotkeyInvalid},
		}
	case m.stopRegistered:
		snap.Capabilities.StopHotkey = Capability{Status: CapabilityAvailable}
	case m.stopConflict:
		reason := m.stopReason
		if reason == "" {
			reason = ReasonHotkeyConflict
		}
		snap.Capabilities.StopHotkey = Capability{
			Status:  CapabilityDegraded,
			Reasons: []string{reason},
		}
	default:
		reason := m.stopReason
		if reason == "" {
			reason = ReasonNotRegistered
		}
		snap.Capabilities.StopHotkey = Capability{
			Status:  CapabilityUnavailable,
			Reasons: []string{reason},
		}
	}

	if m.cfg.doubleEscEnabled {
		snap.Capabilities.DoubleEsc = Capability{Status: CapabilityAvailable}
	} else {
		snap.Capabilities.DoubleEsc = Capability{
			Status:  CapabilityUnavailable,
			Reasons: []string{ReasonDisabled},
		}
	}
	if m.cfg.stopPillEnabled {
		snap.Capabilities.StopPill = Capability{Status: CapabilityAvailable}
	} else {
		snap.Capabilities.StopPill = Capability{
			Status:  CapabilityUnavailable,
			Reasons: []string{ReasonDisabled},
		}
	}
	return snap
}

func defaultPhysicalLimitations() []string {
	return []string{
		LimitationElevatedForegroundLimited,
		LimitationSecureDesktopLimited,
	}
}

func cloneCapability(c Capability) Capability {
	return Capability{
		Status:      c.Status,
		Reasons:     cloneStrings(c.Reasons),
		Limitations: cloneStrings(c.Limitations),
	}
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func appendUniqueString(in []string, value string) []string {
	for _, existing := range in {
		if existing == value {
			return in
		}
	}
	return append(in, value)
}
