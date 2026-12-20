//go:build windows

package runtimecmd

import (
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
)

func TestPressKeyNeedsConfirmation(t *testing.T) {
	confirm := []string{
		"shift+delete",
		"SHIFT+DELETE",
		"shift+del",
		"ctrl+shift+delete",
		"alt+f4",
		"ctrl+w",
		"ctrl+z",
		"win+r",
		"super+c",
		"cmd+space",
		"meta+tab",
		"ctrl+alt+delete",
		// Unparseable chords are treated conservatively as protected.
		"ctrl+",
		"ctrl+a+b",
	}
	for _, key := range confirm {
		if !pressKeyNeedsConfirmation(key) {
			t.Errorf("pressKeyNeedsConfirmation(%q) = false, want true", key)
		}
	}
	noConfirm := []string{
		"ctrl+alt+e",
		"ctrl+a",
		"ctrl+c",
		"ctrl+shift+s",
		"ctrl+f4",
		"alt+tab",
		"enter",
		"Delete",
		"foo",
	}
	for _, key := range noConfirm {
		if pressKeyNeedsConfirmation(key) {
			t.Errorf("pressKeyNeedsConfirmation(%q) = true, want false", key)
		}
	}
}

func TestProtectedTargetPressKeyChordRisk(t *testing.T) {
	s := &rtSession{protectedTargets: []rtProtectedTarget{{ProcessName: "1password"}}}
	snap := &rtSnapshot{processName: "notepad"}
	parsedFor := func(key string) rtcore.ParsedAction {
		return rtcore.ParsedAction{Type: "press_key", Params: map[string]any{"key": key}}
	}
	for _, key := range []string{"shift+delete", "SHIFT+DEL", "alt+f4", "ctrl+w", "ctrl+z", "win+r"} {
		if !s.protectedTargetConfirmLocked(snap, parsedFor(key)) {
			t.Errorf("protectedTargetConfirmLocked(%q) = false, want true", key)
		}
	}
	for _, key := range []string{"ctrl+alt+e", "ctrl+a", "enter", "ctrl+"} {
		// "ctrl+" is malformed and rejected by rtcore before this point; the
		// defense-in-depth classifier treats it as protected, so only check
		// well-formed non-risk chords here.
		if key == "ctrl+" {
			continue
		}
		if s.protectedTargetConfirmLocked(snap, parsedFor(key)) {
			t.Errorf("protectedTargetConfirmLocked(%q) = true, want false", key)
		}
	}
}

func TestKeyboardChordCapabilities(t *testing.T) {
	caps := buildRuntimeCapabilities(rtCapabilityFacts{observeAvailable: true})
	actions, ok := caps["actions"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities.actions is not an object: %#v", caps["actions"])
	}
	global, ok := actions["globalInput"].(map[string]any)
	if !ok || global["status"] != "unavailable" || global["reason"] != "global_input_disabled" {
		t.Fatalf("globalInput must remain unavailable/global_input_disabled: %#v", actions["globalInput"])
	}
	keyboard, ok := actions["keyboard"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities.actions.keyboard is not an object: %#v", actions["keyboard"])
	}
	chords, ok := keyboard["chords"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities.actions.keyboard.chords is not an object: %#v", keyboard["chords"])
	}
	if chords["status"] != "available" {
		t.Fatalf("chords status = %v, want available", chords["status"])
	}
	if chords["method"] != "auto" || chords["methodGlobalAllowed"] != false {
		t.Fatalf("chords method fields = %#v", chords)
	}
	if chords["requiresForegroundTarget"] != true || chords["requiresUIPICompatibleIntegrity"] != true || chords["requiresInteractiveDesktop"] != true {
		t.Fatalf("chords limitation booleans = %#v", chords)
	}
	modifiers, ok := chords["modifiers"].([]string)
	if !ok || strings.Join(modifiers, "+") != "ctrl+alt+shift+win" {
		t.Fatalf("chords modifiers = %#v, want ctrl+alt+shift+win", chords["modifiers"])
	}
	order, ok := chords["canonicalModifierOrder"].([]string)
	if !ok || strings.Join(order, "+") != "ctrl+alt+shift+win" {
		t.Fatalf("chords canonicalModifierOrder = %#v", chords["canonicalModifierOrder"])
	}
	aliases, ok := chords["modifierAliases"].(map[string]any)
	if !ok || aliases["control"] != "ctrl" || aliases["super"] != "win" || aliases["cmd"] != "win" || aliases["meta"] != "win" {
		t.Fatalf("chords modifierAliases = %#v", chords["modifierAliases"])
	}
	limits, ok := chords["limitations"].([]string)
	if !ok {
		t.Fatalf("chords limitations is not a string array: %#v", chords["limitations"])
	}
	joined := strings.Join(limits, ",")
	for _, code := range []string{
		"requires_foreground_target",
		"uipi_higher_integrity_refused",
		"global_hotkeys_may_intercept",
		"secure_attention_sequence_rejected",
		"no_generic_global_input",
	} {
		if !strings.Contains(joined, code) {
			t.Errorf("chords limitations missing %q: %v", code, limits)
		}
	}

	if _, hasReason := chords["reason"]; hasReason {
		t.Fatalf("available chords unexpectedly include reason: %#v", chords["reason"])
	}

	unavailable := buildRuntimeCapabilities(rtCapabilityFacts{observeAvailable: false})
	uActions := unavailable["actions"].(map[string]any)
	uChords := uActions["keyboard"].(map[string]any)["chords"].(map[string]any)
	if uChords["status"] != "unavailable" || uChords["reason"] != "powershell_backend_unavailable" {
		t.Fatalf("unavailable chords = %#v", uChords)
	}
	uGlobal := uActions["globalInput"].(map[string]any)
	if uGlobal["status"] != "unavailable" || uGlobal["reason"] != "global_input_disabled" {
		t.Fatalf("globalInput changed when backend unavailable: %#v", uGlobal)
	}
}

func TestRealtimePressKeyChordDispatch(t *testing.T) {
	h := newRTTestHarness(t)
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	h.initAndStart()
	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	line := `{"type":"press_key","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"key":"ctrl+alt+e"}}` + "\n"
	id := h.send("actions.append", map[string]any{"streamId": "chord1", "appendSeq": 0, "delta": line})
	res := h.peer.waitResult(t, id).(map[string]any)
	if res["parsedCount"].(int64) != 1 {
		t.Fatalf("chord append parsedCount = %#v, want 1", res["parsedCount"])
	}
	notif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["type"] == "press_key"
	})
	if notif["status"] != "ok" || notif["delivery"] != "delivered" {
		t.Fatalf("chord action result = %#v, want ok/delivered", notif)
	}
	finishID := h.send("actions.finish", map[string]any{"streamId": "chord1", "finalAppendSeq": 0})
	h.peer.waitResult(t, finishID)

	// A fully injected chord that changed the foreground is still a completed
	// delivery: it must report ok/delivered with the change surfaced as an
	// extra and a limitation, not as a failed action.
	fakeObs.set(func(f *fakeObsState) { f.actionForegroundChanged = true })
	line2 := `{"type":"press_key","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"key":"ctrl+alt+e"}}` + "\n"
	id2 := h.send("actions.append", map[string]any{"streamId": "chord2", "appendSeq": 0, "delta": line2})
	res2 := h.peer.waitResult(t, id2).(map[string]any)
	if res2["parsedCount"].(int64) != 1 {
		t.Fatalf("foreground-changed chord append parsedCount = %#v, want 1", res2["parsedCount"])
	}
	notif2 := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		return p["streamId"] == "chord2"
	})
	if notif2["status"] != "ok" || notif2["delivery"] != "delivered" || notif2["foregroundChanged"] != true {
		t.Fatalf("foreground-changed chord result = %#v, want ok/delivered with foregroundChanged", notif2)
	}
	if !hasString(notif2["limitations"], "foreground_changed_after_chord_delivery") {
		t.Fatalf("foreground-changed chord limitations = %#v", notif2["limitations"])
	}

	fakeObs.mu.Lock()
	defer fakeObs.mu.Unlock()
	if len(fakeObs.actionReqs) != 2 {
		t.Fatalf("chord dispatch count = %d, want 2", len(fakeObs.actionReqs))
	}
	req := fakeObs.actionReqs[0]
	if req["action_type"] != "press_key" || req["key"] != "ctrl+alt+e" {
		t.Fatalf("chord dispatch request = %#v", req)
	}
	if _, hasMethod := req["method"]; hasMethod {
		t.Fatalf("realtime dispatch unexpectedly exposed a generic method field: %#v", req)
	}
}

func TestRealtimePressKeyMalformedChordRejected(t *testing.T) {
	h := newRTTestHarness(t)
	fakeObs := newFakeObsState()
	fakeObs.install(t)
	h.initAndStart()
	obs := h.observe(100)
	snapID, _ := obs["snapshotId"].(string)
	line := `{"type":"press_key","target":{"kind":"element","snapshotId":"` + snapID + `","elementIndex":0},"params":{"key":"ctrl+a+b"}}` + "\n"
	id := h.send("actions.append", map[string]any{"streamId": "badchord", "appendSeq": 0, "delta": line})
	rtErr := h.peer.waitError(t, id)
	if rtErr == nil || rtErr.OcuCode != "protocol/invalid_params" {
		t.Fatalf("malformed chord error = %#v, want protocol/invalid_params", rtErr)
	}
	if field, _ := rtErr.Details["field"].(string); field != "params.key" {
		t.Fatalf("malformed chord error field = %#v, want params.key", rtErr.Details)
	}
	if reason, _ := rtErr.Details["reason"].(string); reason != "chord_multiple_base_keys" {
		t.Fatalf("malformed chord error reason = %#v, want chord_multiple_base_keys", rtErr.Details)
	}
	fakeObs.mu.Lock()
	if len(fakeObs.actionReqs) != 0 {
		t.Fatalf("malformed chord reached backend: %#v", fakeObs.actionReqs)
	}
	fakeObs.mu.Unlock()
}

func TestRealtimePressKeyMethodGlobalStillDenied(t *testing.T) {
	h := newRTTestHarness(t)
	h.initAndStart()
	line := `{"type":"press_key","target":{"kind":"element","snapshotId":"snap_1","elementIndex":0},"params":{"method":"global","key":"ctrl+a"}}` + "\n"
	id := h.send("actions.append", map[string]any{"streamId": "pressglobal", "appendSeq": 0, "delta": line})
	res := h.peer.waitResult(t, id).(map[string]any)
	if res["parsedCount"].(int64) != 1 || res["queueDepth"].(int) != 0 {
		t.Fatalf("global press_key line must be rejected without queueing: %#v", res)
	}
	notif := h.peer.waitNotification(t, "notifications/action.result", func(p map[string]any) bool {
		errObj, _ := p["error"].(map[string]any)
		return errObj != nil && errObj["ocuCode"] == "safety/global_input_disabled"
	})
	if notif["status"] != "denied" || notif["delivery"] != "not_started" {
		t.Fatalf("global press_key result = %#v, want denied/not_started", notif)
	}
}
