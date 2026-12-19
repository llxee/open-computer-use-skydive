package input

import (
	"reflect"
	"sync"
	"testing"
)

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func assertStatusValid(t *testing.T, name string, c Capability) {
	t.Helper()
	switch c.Status {
	case CapabilityAvailable, CapabilityDegraded, CapabilityUnavailable:
	default:
		t.Fatalf("%s has invalid capability status %q", name, c.Status)
	}
}

func TestHotkeyManagerDefaults(t *testing.T) {
	if DefaultStopHotkey != "Ctrl+Alt+Shift+Esc" {
		t.Fatalf("DefaultStopHotkey = %q", DefaultStopHotkey)
	}
	if DefaultDoubleEscWindowMs != 1000 {
		t.Fatalf("DefaultDoubleEscWindowMs = %d", DefaultDoubleEscWindowMs)
	}
	for _, cfg := range []HotkeyConfig{{}, DefaultHotkeyConfig()} {
		m := NewHotkeyManager(cfg)
		snap := m.Snapshot()
		if snap.StopHotkey != DefaultStopHotkey {
			t.Fatalf("default stop hotkey = %q", snap.StopHotkey)
		}
		if snap.StopHotkeyRegistered || snap.StopHotkeyConflict {
			t.Fatalf("fresh hotkey registration state = %#v", snap)
		}
		if !snap.DoubleEscEnabled || snap.DoubleEscWindowMs != DefaultDoubleEscWindowMs {
			t.Fatalf("double Esc defaults = enabled:%v window:%d", snap.DoubleEscEnabled, snap.DoubleEscWindowMs)
		}
		if !snap.StopPillEnabled || snap.StopPillVisible {
			t.Fatalf("stop pill defaults = enabled:%v visible:%v", snap.StopPillEnabled, snap.StopPillVisible)
		}

		caps := snap.Capabilities
		if caps.PhysicalInput.Status != CapabilityAvailable || len(caps.PhysicalInput.Reasons) != 0 {
			t.Fatalf("physical input capability = %#v", caps.PhysicalInput)
		}
		if !reflect.DeepEqual(caps.PhysicalInput.Limitations, []string{LimitationElevatedForegroundLimited, LimitationSecureDesktopLimited}) {
			t.Fatalf("physical input limitations = %v", caps.PhysicalInput.Limitations)
		}
		if caps.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(caps.StopHotkey.Reasons, []string{ReasonNotRegistered}) {
			t.Fatalf("stop hotkey capability before registration = %#v", caps.StopHotkey)
		}
		if caps.DoubleEsc.Status != CapabilityAvailable || caps.StopPill.Status != CapabilityAvailable {
			t.Fatalf("stop entry capabilities = %#v / %#v", caps.DoubleEsc, caps.StopPill)
		}

		got := m.Config()
		if got.StopHotkey != DefaultStopHotkey || got.DoubleEscDisabled || got.DoubleEscWindowMs != 1000 || got.StopPillDisabled {
			t.Fatalf("Config() = %#v", got)
		}

		// Snapshots are deep copies.
		snap.Capabilities.PhysicalInput.Limitations[0] = "mutated"
		next := m.Snapshot()
		if next.Capabilities.PhysicalInput.Limitations[0] != LimitationElevatedForegroundLimited {
			t.Fatalf("snapshot aliased limitations: %v", next.Capabilities.PhysicalInput.Limitations)
		}
		snap.Capabilities.StopHotkey.Reasons[0] = "mutated"
		next = m.Snapshot()
		if next.Capabilities.StopHotkey.Reasons[0] != ReasonNotRegistered {
			t.Fatalf("snapshot aliased reasons: %v", next.Capabilities.StopHotkey.Reasons)
		}
	}
}

func TestHotkeyManagerRegistrationConflictAndInvalidCombos(t *testing.T) {
	m := NewHotkeyManager(DefaultHotkeyConfig())

	snap := m.ReportStopHotkeyRegistered()
	if !snap.StopHotkeyRegistered || snap.StopHotkeyConflict {
		t.Fatalf("registered snapshot = %#v", snap)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityAvailable || len(snap.Capabilities.StopHotkey.Reasons) != 0 {
		t.Fatalf("registered stop hotkey capability = %#v", snap.Capabilities.StopHotkey)
	}

	// Conflict is reported, never thrown/panicked, and degrades only the
	// stop hotkey capability; double Esc and stop pill remain available.
	snap = m.ReportStopHotkeyConflict("")
	if snap.StopHotkeyRegistered || !snap.StopHotkeyConflict {
		t.Fatalf("conflict snapshot = %#v", snap)
	}
	if snap.StopHotkey != DefaultStopHotkey {
		t.Fatalf("conflict changed stop hotkey: %q", snap.StopHotkey)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityDegraded || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonHotkeyConflict}) {
		t.Fatalf("conflict stop hotkey capability = %#v", snap.Capabilities.StopHotkey)
	}
	if snap.Capabilities.DoubleEsc.Status != CapabilityAvailable || snap.Capabilities.StopPill.Status != CapabilityAvailable {
		t.Fatalf("fallback stop entries degraded: %#v", snap.Capabilities)
	}
	if snap.Capabilities.PhysicalInput.Status != CapabilityAvailable {
		t.Fatalf("physical input degraded by hotkey conflict: %#v", snap.Capabilities.PhysicalInput)
	}

	snap = m.ApplyStopHotkeyRegistration(HotkeyRegistrationResult{Unavailable: true, Reason: "secure_desktop_limited"})
	if snap.StopHotkeyConflict || snap.StopHotkeyRegistered {
		t.Fatalf("unavailable snapshot = %#v", snap)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{"secure_desktop_limited"}) {
		t.Fatalf("unavailable capability = %#v", snap.Capabilities.StopHotkey)
	}

	snap = m.ReportStopHotkeyUnavailable("")
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonHotkeyUnavailable}) {
		t.Fatalf("default unavailable capability = %#v", snap.Capabilities.StopHotkey)
	}

	snap = m.ReportStopHotkeyRegistered()
	if snap.Capabilities.StopHotkey.Status != CapabilityAvailable {
		t.Fatalf("re-registration did not recover: %#v", snap.Capabilities.StopHotkey)
	}

	// Reconfiguring the hotkey canonicalizes it and resets registration.
	snap = m.SetConfig(HotkeyConfig{StopHotkey: "shift+ctrl+f12"})
	if snap.StopHotkey != "Ctrl+Shift+F12" {
		t.Fatalf("canonical hotkey = %q", snap.StopHotkey)
	}
	if snap.StopHotkeyRegistered || snap.StopHotkeyConflict {
		t.Fatalf("reconfigured registration state = %#v", snap)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonNotRegistered}) {
		t.Fatalf("reconfigured capability = %#v", snap.Capabilities.StopHotkey)
	}
	snap = m.ReportStopHotkeyRegistered()
	if !snap.StopHotkeyRegistered || snap.Capabilities.StopHotkey.Status != CapabilityAvailable {
		t.Fatalf("custom hotkey registration = %#v", snap)
	}

	// Reconfiguring unrelated fields keeps a successful stop hotkey
	// registration.
	snap = m.SetConfig(HotkeyConfig{StopHotkey: "ctrl+shift+f12", DoubleEscWindowMs: 750})
	if !snap.StopHotkeyRegistered || snap.DoubleEscWindowMs != 750 {
		t.Fatalf("unrelated reconfiguration reset registration: %#v", snap)
	}

	// Invalid hotkey is reported honestly without throwing and cannot be
	// faked into available by a helper success.
	snap = m.SetConfig(HotkeyConfig{StopHotkey: "Ctrl+Alt+NotAKey"})
	if snap.StopHotkey != "Ctrl+Alt+NotAKey" {
		t.Fatalf("invalid hotkey raw value = %q", snap.StopHotkey)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonHotkeyInvalid}) {
		t.Fatalf("invalid hotkey capability = %#v", snap.Capabilities.StopHotkey)
	}
	snap = m.ReportStopHotkeyConflict("")
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonHotkeyInvalid}) {
		t.Fatalf("conflict on invalid hotkey faked degraded: %#v", snap.Capabilities.StopHotkey)
	}
	snap = m.ReportStopHotkeyRegistered()
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable {
		t.Fatalf("success on invalid hotkey faked available: %#v", snap.Capabilities.StopHotkey)
	}

	snap = m.SetConfig(DefaultHotkeyConfig())
	if snap.StopHotkey != DefaultStopHotkey || snap.Capabilities.StopHotkey.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopHotkey.Reasons, []string{ReasonNotRegistered}) {
		t.Fatalf("recovered default config = %#v", snap)
	}
	if snap = m.ReportStopHotkeyRegistered(); snap.Capabilities.StopHotkey.Status != CapabilityAvailable {
		t.Fatalf("register after recovery = %#v", snap.Capabilities.StopHotkey)
	}

	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", DefaultStopHotkey, true},
		{"  ctrl + alt + shift + escape  ", DefaultStopHotkey, true},
		{"shift+ctrl+esc", "Ctrl+Shift+Esc", true},
		{"win+alt+f12", "Alt+Win+F12", true},
		{"Ctrl+Esc", "Ctrl+Esc", true},
		{"Esc", "", false},
		{"Ctrl+Ctrl+Esc", "", false},
		{"Ctrl++Esc", "", false},
		{"Ctrl+Alt+NotAKey", "", false},
	}
	for _, tc := range cases {
		got, ok := CanonicalizeHotkey(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("CanonicalizeHotkey(%q) = %q,%v want %q,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestHotkeyManagerDoubleEscAndStopPill(t *testing.T) {
	m := NewHotkeyManager(DefaultHotkeyConfig())

	if snap := m.ShowStopPill(); !snap.StopPillVisible {
		t.Fatalf("ShowStopPill = %#v", snap)
	}
	if snap := m.HideStopPill(); snap.StopPillVisible {
		t.Fatalf("HideStopPill = %#v", snap)
	}
	if snap := m.ShowStopPill(); !snap.StopPillVisible {
		t.Fatalf("ShowStopPill again = %#v", snap)
	}

	// Disabling the stop pill hides it and reports unavailable/disabled.
	snap := m.SetConfig(HotkeyConfig{StopPillDisabled: true})
	if snap.StopPillEnabled || snap.StopPillVisible {
		t.Fatalf("disabled pill = %#v", snap)
	}
	if snap.Capabilities.StopPill.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.StopPill.Reasons, []string{ReasonDisabled}) {
		t.Fatalf("disabled pill capability = %#v", snap.Capabilities.StopPill)
	}
	if snap = m.ShowStopPill(); snap.StopPillVisible {
		t.Fatalf("ShowStopPill while disabled = %#v", snap)
	}

	snap = m.SetConfig(HotkeyConfig{})
	if !snap.StopPillEnabled || snap.StopPillVisible || snap.Capabilities.StopPill.Status != CapabilityAvailable {
		t.Fatalf("re-enabled pill = %#v", snap)
	}
	if snap = m.ShowStopPill(); !snap.StopPillVisible {
		t.Fatalf("ShowStopPill after re-enable = %#v", snap)
	}

	// Double Esc is configurable and reports unavailable/disabled.
	snap = m.SetDoubleEsc(false, 0)
	if snap.DoubleEscEnabled || snap.DoubleEscWindowMs != DefaultDoubleEscWindowMs {
		t.Fatalf("disabled double Esc = %#v", snap)
	}
	if snap.Capabilities.DoubleEsc.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.DoubleEsc.Reasons, []string{ReasonDisabled}) {
		t.Fatalf("disabled double Esc capability = %#v", snap.Capabilities.DoubleEsc)
	}
	snap = m.SetDoubleEsc(true, 750)
	if !snap.DoubleEscEnabled || snap.DoubleEscWindowMs != 750 || snap.Capabilities.DoubleEsc.Status != CapabilityAvailable {
		t.Fatalf("enabled double Esc = %#v", snap)
	}
	snap = m.SetDoubleEsc(true, -1)
	if snap.DoubleEscWindowMs != DefaultDoubleEscWindowMs {
		t.Fatalf("non-positive window did not default: %#v", snap)
	}
	cfg := m.Config()
	if cfg.DoubleEscDisabled || cfg.DoubleEscWindowMs != DefaultDoubleEscWindowMs || cfg.StopPillDisabled {
		t.Fatalf("Config after updates = %#v", cfg)
	}
}

func TestHotkeyManagerMonitorLimitationsAndIndependentCapabilities(t *testing.T) {
	m := NewHotkeyManager(DefaultHotkeyConfig())

	snap := m.ReportMonitorLimited("elevated_foreground_limited")
	phys := snap.Capabilities.PhysicalInput
	if phys.Status != CapabilityDegraded || !containsString(phys.Reasons, "elevated_foreground_limited") {
		t.Fatalf("limited physical capability = %#v", phys)
	}
	if !containsString(phys.Limitations, LimitationElevatedForegroundLimited) || !containsString(phys.Limitations, LimitationSecureDesktopLimited) {
		t.Fatalf("limitations lost = %#v", phys.Limitations)
	}
	if snap.Capabilities.StopHotkey.Status != CapabilityUnavailable {
		t.Fatalf("hotkey capability changed by monitor limitation: %#v", snap.Capabilities.StopHotkey)
	}

	// Secure desktop limitation can be added alongside the first reason.
	snap = m.ReportMonitorLimited("secure_desktop_limited")
	phys = snap.Capabilities.PhysicalInput
	if !containsString(phys.Reasons, "elevated_foreground_limited") || !containsString(phys.Reasons, "secure_desktop_limited") {
		t.Fatalf("reasons = %v", phys.Reasons)
	}
	if phys.Status != CapabilityDegraded {
		t.Fatalf("status = %s", phys.Status)
	}

	// Hotkey conflict is tracked independently from physical input state.
	snap = m.ReportStopHotkeyConflict("")
	if snap.Capabilities.StopHotkey.Status != CapabilityDegraded || snap.Capabilities.PhysicalInput.Status != CapabilityDegraded {
		t.Fatalf("independent capabilities = %#v", snap.Capabilities)
	}

	// Empty reason gets an explicit reason code.
	fresh := NewHotkeyManager(DefaultHotkeyConfig())
	snap = fresh.ReportMonitorLimited("")
	if !containsString(snap.Capabilities.PhysicalInput.Reasons, ReasonMonitorLimited) {
		t.Fatalf("empty limited reason = %#v", snap.Capabilities.PhysicalInput)
	}
	snap = fresh.ReportMonitorAvailable()
	if snap.Capabilities.PhysicalInput.Status != CapabilityAvailable || len(snap.Capabilities.PhysicalInput.Reasons) != 0 {
		t.Fatalf("restored physical capability = %#v", snap.Capabilities.PhysicalInput)
	}
	if !containsString(snap.Capabilities.PhysicalInput.Limitations, LimitationElevatedForegroundLimited) {
		t.Fatalf("restored limitations = %v", snap.Capabilities.PhysicalInput.Limitations)
	}

	snap = fresh.SetPhysicalInputStatus(CapabilityUnavailable, "secure_desktop_limited")
	if snap.Capabilities.PhysicalInput.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.PhysicalInput.Reasons, []string{"secure_desktop_limited"}) {
		t.Fatalf("unavailable physical capability = %#v", snap.Capabilities.PhysicalInput)
	}
	snap = fresh.SetPhysicalInputStatus(CapabilityDegraded, "")
	if snap.Capabilities.PhysicalInput.Status != CapabilityDegraded || len(snap.Capabilities.PhysicalInput.Reasons) != 0 {
		t.Fatalf("degraded without reason = %#v", snap.Capabilities.PhysicalInput)
	}
	snap = fresh.SetPhysicalInputStatus(CapabilityStatus("bogus"), "")
	if snap.Capabilities.PhysicalInput.Status != CapabilityUnavailable || !reflect.DeepEqual(snap.Capabilities.PhysicalInput.Reasons, []string{ReasonMonitorLimited}) {
		t.Fatalf("bogus status = %#v", snap.Capabilities.PhysicalInput)
	}
}

func TestHotkeyManagerConcurrentSafety(t *testing.T) {
	m := NewHotkeyManager(DefaultHotkeyConfig())
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				var snap HotkeySnapshot
				switch (g + i) % 6 {
				case 0:
					snap = m.SetConfig(HotkeyConfig{StopHotkey: "Ctrl+Shift+F12", DoubleEscWindowMs: 500})
				case 1:
					snap = m.SetConfig(DefaultHotkeyConfig())
				case 2:
					snap = m.ReportStopHotkeyConflict("")
				case 3:
					snap = m.ReportStopHotkeyRegistered()
				case 4:
					snap = m.ShowStopPill()
				default:
					snap = m.HideStopPill()
				}
				assertStatusValid(t, "physical", snap.Capabilities.PhysicalInput)
				assertStatusValid(t, "stopHotkey", snap.Capabilities.StopHotkey)
				assertStatusValid(t, "doubleEsc", snap.Capabilities.DoubleEsc)
				assertStatusValid(t, "stopPill", snap.Capabilities.StopPill)
				if snap.StopHotkey == "" {
					t.Errorf("empty stop hotkey in snapshot")
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
