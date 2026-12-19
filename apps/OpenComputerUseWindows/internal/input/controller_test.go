package input

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func eventOfType(events []ControllerEvent, eventType string) (ControllerEvent, bool) {
	for _, ev := range events {
		if ev.Type == eventType {
			return ev, true
		}
	}
	return ControllerEvent{}, false
}

func eventTypes(events []ControllerEvent) []string {
	types := make([]string, len(events))
	for i, ev := range events {
		types[i] = ev.Type
	}
	return types
}

func attachedController(t *testing.T, opts ControllerOptions) (*Controller, *HeldInputRegistry) {
	t.Helper()
	reg := NewHeldInputRegistry()
	ctrl := NewController(reg, opts)
	tr := ctrl.Attach(1_000_000)
	if !tr.Accepted {
		t.Fatalf("Attach not accepted: %#v", tr)
	}
	if err := ctrl.RecordObservation("snap-0", 1_100_000); err != nil {
		t.Fatalf("RecordObservation: %v", err)
	}
	return ctrl, reg
}

func TestControllerAttachInitialStateAndDetachedGuards(t *testing.T) {
	ctrl := NewController(nil, ControllerOptions{})
	initial := ctrl.Snapshot()
	if initial.Control != ControlNone || initial.Execution != ExecutionIdle || initial.Epoch != 0 || initial.Revision != 0 {
		t.Fatalf("initial snapshot = %#v", initial)
	}
	if initial.MediaPaused || !initial.MediaPauseOnTakeover || !initial.MediaPauseOnStop || initial.MediaResumeOnResume {
		t.Fatalf("initial policy = %#v", initial)
	}
	if initial.RegularTakeoverAllowed {
		t.Fatal("detached controller allowed regular takeover")
	}

	var listened []ControllerEvent
	unsub := ctrl.OnEvent(func(ev ControllerEvent) { listened = append(listened, ev) })
	defer unsub()

	tr := ctrl.Attach(1_000_000)
	if !tr.Accepted || len(tr.Events) != 1 || tr.Event.Type != EventControlAttach {
		t.Fatalf("Attach transition = %#v", tr)
	}
	snap := ctrl.Snapshot()
	if snap.Control != ControlAgent || snap.Execution != ExecutionIdle || snap.Epoch != 1 || snap.Revision != 1 {
		t.Fatalf("attached snapshot = %#v", snap)
	}
	if !snap.ObservationRequired || !snap.RegularTakeoverAllowed {
		t.Fatalf("attached guards = %#v", snap)
	}
	if tr.Event.Revision != 1 || tr.Event.Epoch != 1 || tr.Event.NowUs != 1_000_000 {
		t.Fatalf("attach event = %#v", tr.Event)
	}

	again := ctrl.Attach(1_200_000)
	if again.Accepted || len(again.Events) != 0 || ctrl.Snapshot().Revision != 1 || ctrl.Snapshot().Epoch != 1 {
		t.Fatalf("second Attach was not idempotent: %#v", again)
	}

	// Actions require a fresh observation.
	if err := ctrl.QueueAction("act-1", 1_200_000); !errors.Is(err, ErrObservationRequired) {
		t.Fatalf("QueueAction without observation = %v", err)
	}
	if err := ctrl.RecordObservation("", 1_100_000); !errors.Is(err, ErrObservationInvalid) {
		t.Fatalf("RecordObservation empty = %v", err)
	}
	if err := ctrl.RecordObservation("snap-0", 1_100_000); err != nil {
		t.Fatalf("RecordObservation: %v", err)
	}
	snap = ctrl.Snapshot()
	if snap.FreshObservationID != "snap-0" || snap.FreshObservationAtUs != 1_100_000 || snap.ObservationRequired {
		t.Fatalf("observation snapshot = %#v", snap)
	}
	if snap.Revision != 1 {
		t.Fatalf("observation changed revision: %d", snap.Revision)
	}
	if err := ctrl.QueueAction("", 1_200_000); !errors.Is(err, ErrActionInvalid) {
		t.Fatalf("QueueAction empty = %v", err)
	}
	if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
		t.Fatalf("QueueAction: %v", err)
	}
	snap = ctrl.Snapshot()
	if snap.Execution != ExecutionRunning || snap.RunningActionID != "act-1" || snap.Revision != 2 {
		t.Fatalf("running snapshot = %#v", snap)
	}

	// Listener received attach and action.started; unsubscribing stops delivery.
	if len(listened) != 2 || listened[0].Type != EventControlAttach || listened[1].Type != EventActionStarted {
		t.Fatalf("listened = %#v", listened)
	}
	unsub()
	unsub()
	ctrl.QueueAction("act-2", 1_200_001)
	if len(listened) != 2 {
		t.Fatalf("listener called after unsubscribe: %#v", listened)
	}

	// Detached guards.
	detached := NewController(nil, ControllerOptions{})
	if tr := detached.OnTakeover(TakeoverEvent{}, 1); tr.Accepted || tr.Snapshot.Control != ControlNone {
		t.Fatalf("detached OnTakeover = %#v", tr)
	}
	if tr, err := detached.OnStop(StopSourceDoubleEsc, 1); err != nil || tr.Accepted {
		t.Fatalf("detached OnStop = %#v err=%v", tr, err)
	}
	if tr := detached.OnControlPause(1); tr.Accepted {
		t.Fatalf("detached OnControlPause = %#v", tr)
	}
	if tr := detached.OnControlStop(1); tr.Accepted {
		t.Fatalf("detached OnControlStop = %#v", tr)
	}
	if _, err := detached.Resume(ResumeRequest{CommandID: "c", ExpectedEpoch: 0}, 1); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("detached Resume = %v", err)
	}
	if err := detached.RecordObservation("snap", 1); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("detached RecordObservation = %v", err)
	}
	if err := detached.QueueAction("act", 1); !errors.Is(err, ErrNotAgentControl) {
		t.Fatalf("detached QueueAction = %v", err)
	}
}

func TestControllerTakeoverReleasesPausesAndInvalidatesConsent(t *testing.T) {
	ctrl, reg := attachedController(t, ControllerOptions{})
	if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
		t.Fatalf("QueueAction act-1: %v", err)
	}
	if err := ctrl.QueueAction("act-2", 1_200_001); err != nil {
		t.Fatalf("QueueAction act-2: %v", err)
	}
	for _, lease := range []HeldLease{
		{LeaseID: "mod-ctrl", ActionID: "act-1", Kind: LeaseKindModifier, Code: 0x11},
		{LeaseID: "key-a", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41},
		{LeaseID: "mouse-left", ActionID: "act-1", Kind: LeaseKindMouseButton, Code: 0},
	} {
		if _, err := reg.Acquire(lease); err != nil {
			t.Fatalf("Acquire %s: %v", lease.LeaseID, err)
		}
	}
	if err := ctrl.RequestConsent("consent-1", 1_300_000); err != nil {
		t.Fatalf("RequestConsent: %v", err)
	}
	before := ctrl.Snapshot()
	if before.Execution != ExecutionAwaitingConsent || before.PendingConsentID != "consent-1" || before.Epoch != 1 {
		t.Fatalf("before takeover = %#v", before)
	}

	var listened []ControllerEvent
	ctrl.OnEvent(func(ev ControllerEvent) { listened = append(listened, ev) })

	tr := ctrl.OnTakeover(TakeoverEvent{
		TimestampUs:    1_400_000,
		Detector:       "mouse_move",
		Code:           1,
		HelperReleased: []string{"helper-lease"},
		HelperFailed:   []string{"helper-failed"},
		HelperUnknown:  []string{"helper-unknown"},
	}, 1_400_000)
	if !tr.Accepted {
		t.Fatalf("takeover not accepted: %#v", tr)
	}
	snap := tr.Snapshot
	if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonUserTakeover {
		t.Fatalf("takeover state = %#v", snap)
	}
	if snap.PendingConsentID != "" || snap.PendingActions != nil || len(snap.PendingActions) != 0 {
		t.Fatalf("takeover did not clear pending state: %#v", snap)
	}
	if !snap.ObservationRequired || snap.FreshObservationID != "" {
		t.Fatalf("takeover did not require fresh observation: %#v", snap)
	}
	if !snap.MediaPaused || !snap.MediaPauseOnTakeover {
		t.Fatalf("takeover media pause = %#v", snap)
	}
	if snap.Epoch != before.Epoch {
		t.Fatalf("ordinary takeover changed epoch: %d -> %d", before.Epoch, snap.Epoch)
	}
	if snap.Revision != before.Revision+1 {
		t.Fatalf("takeover revision = %d, want %d", snap.Revision, before.Revision+1)
	}
	if snap.RunningActionID != "act-1" {
		t.Fatalf("running action should await boundary: %#v", snap)
	}
	if snap.RegularTakeoverAllowed {
		t.Fatal("takeover state allowed regular takeover")
	}

	wantReleased := []string{"mouse-left", "key-a", "mod-ctrl"}
	if got := leaseIDsFromLeases(tr.Released); !reflect.DeepEqual(got, wantReleased) {
		t.Fatalf("released = %v, want %v", got, wantReleased)
	}
	if len(tr.Failed) != 0 || len(tr.Unknown) != 0 {
		t.Fatalf("unexpected release failures: %#v", tr)
	}
	if !reflect.DeepEqual(tr.CancelledPending, []string{"act-2"}) || tr.InterruptedAction != "act-1" {
		t.Fatalf("action cancellation = pending:%v interrupted:%q", tr.CancelledPending, tr.InterruptedAction)
	}
	if tr.InvalidatedConsentID != "consent-1" {
		t.Fatalf("invalidated consent = %q", tr.InvalidatedConsentID)
	}
	if !tr.MediaPauseRequested {
		t.Fatal("media pause not requested")
	}
	if !reflect.DeepEqual(tr.HelperReleased, []string{"helper-lease"}) || !reflect.DeepEqual(tr.HelperFailed, []string{"helper-failed"}) || !reflect.DeepEqual(tr.HelperUnknown, []string{"helper-unknown"}) {
		t.Fatalf("helper lists not carried through: %#v", tr)
	}
	if summary := reg.Summary(); summary.Held != 0 || summary.Released != 3 || len(summary.Active) != 0 {
		t.Fatalf("registry after takeover = %#v", summary)
	}

	primary := tr.Event
	if primary.Type != EventTakeover || primary.PauseReason != PauseReasonUserTakeover || primary.Source != "mouse_move" || primary.Detector != "mouse_move" {
		t.Fatalf("primary event = %#v", primary)
	}
	if primary.Revision != snap.Revision || primary.Epoch != snap.Epoch || primary.NowUs != 1_400_000 {
		t.Fatalf("primary event metadata = %#v", primary)
	}
	if !reflect.DeepEqual(primary.LeaseIDs, wantReleased) || !primary.MediaPauseRequested {
		t.Fatalf("primary event payload = %#v", primary)
	}
	if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventTakeover, EventConsentInvalidated, EventMediaPause}) {
		t.Fatalf("events = %v", eventTypes(tr.Events))
	}
	if !reflect.DeepEqual(tr.Events, listened) {
		t.Fatalf("listener events = %#v, want %#v", listened, tr.Events)
	}
	consentEv, _ := eventOfType(tr.Events, EventConsentInvalidated)
	if consentEv.ConsentID != "consent-1" {
		t.Fatalf("consent invalidated event = %#v", consentEv)
	}
	mediaEv, _ := eventOfType(tr.Events, EventMediaPause)
	if !mediaEv.MediaPauseRequested || mediaEv.Execution != ExecutionPaused {
		t.Fatalf("media pause event = %#v", mediaEv)
	}

	// Old consent approval is stale and cannot resume or approve.
	if stale, err := ctrl.ResolveConsent("consent-1", true, 1_450_000); !errors.Is(err, ErrConsentStale) || stale.Accepted {
		t.Fatalf("stale consent = %#v err=%v", stale, err)
	}
	if got := ctrl.Snapshot(); got.Revision != snap.Revision || got.PauseReason != PauseReasonUserTakeover || got.PendingConsentID != "" {
		t.Fatalf("stale consent changed state: %#v", got)
	}

	// Interrupted action boundary is acknowledged without restarting queued
	// work.
	boundary := ctrl.OnActionBoundary("act-1", 1_500_000)
	if boundary.Stale || boundary.Completed || !boundary.Interrupted || boundary.ActionID != "act-1" {
		t.Fatalf("boundary = %#v", boundary)
	}
	if boundary.NextActionID != "" || boundary.InvalidatedConsentID != "" {
		t.Fatalf("unexpected boundary payload: %#v", boundary)
	}
	if !reflect.DeepEqual(eventTypes(boundary.Events), []string{EventActionInterrupted}) {
		t.Fatalf("boundary events = %v", eventTypes(boundary.Events))
	}
	after := ctrl.Snapshot()
	if after.RunningActionID != "" || after.Execution != ExecutionPaused || after.PauseReason != PauseReasonUserTakeover || len(after.PendingActions) != 0 {
		t.Fatalf("state after interrupted boundary = %#v", after)
	}
	if after.Revision != snap.Revision+1 {
		t.Fatalf("boundary revision = %d, want %d", after.Revision, snap.Revision+1)
	}
	if boundary.Snapshot.Revision != after.Revision {
		t.Fatalf("boundary snapshot revision = %d", boundary.Snapshot.Revision)
	}
}

func TestControllerResumeRequiresEpochObservationAndDoesNotReplay(t *testing.T) {
	ctrl, reg := attachedController(t, ControllerOptions{})
	if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
		t.Fatalf("QueueAction act-1: %v", err)
	}
	if err := ctrl.QueueAction("act-2", 1_200_001); err != nil {
		t.Fatalf("QueueAction act-2: %v", err)
	}
	if _, err := reg.Acquire(HeldLease{LeaseID: "lease-key", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41}); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	tr := ctrl.OnTakeover(TakeoverEvent{Detector: "key_down"}, 2_000_000)
	if !tr.Accepted {
		t.Fatalf("takeover not accepted: %#v", tr)
	}
	paused := ctrl.Snapshot()
	if paused.Epoch != 1 || paused.MediaPaused != true {
		t.Fatalf("paused snapshot = %#v", paused)
	}

	var resumeEvents []ControllerEvent
	ctrl.OnEvent(func(ev ControllerEvent) {
		if ev.Type == EventResume || ev.Type == EventMediaResume || ev.Type == EventActionStarted {
			resumeEvents = append(resumeEvents, ev)
		}
	})

	// Wrong epoch is rejected before observation checks.
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 99}, 2_100_000); !errors.Is(err, ErrEpochMismatch) {
		t.Fatalf("wrong epoch resume = %v", err)
	}
	if len(resumeEvents) != 0 {
		t.Fatalf("rejected resume emitted events: %#v", resumeEvents)
	}
	if _, err := ctrl.Resume(ResumeRequest{ExpectedEpoch: 1}, 2_100_000); !errors.Is(err, ErrCommandIDRequired) {
		t.Fatalf("resume without commandId = %v", err)
	}
	// Fresh observation is required.
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 1, ObservationID: "snap-0"}, 2_100_000); !errors.Is(err, ErrObservationRequired) {
		t.Fatalf("resume without fresh observation = %v", err)
	}
	if err := ctrl.RecordObservation("snap-1", 2_100_000); err != nil {
		t.Fatalf("RecordObservation: %v", err)
	}
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 1, ObservationID: "snap-0"}, 2_100_000); !errors.Is(err, ErrObservationMismatch) {
		t.Fatalf("resume with stale observation = %v", err)
	}
	// Interrupted action boundary must be resolved first.
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 1, ObservationID: "snap-1"}, 2_150_000); !errors.Is(err, ErrActionInFlight) {
		t.Fatalf("resume with action in flight = %v", err)
	}
	if got := ctrl.Snapshot(); got.Control != ControlUser || got.Execution != ExecutionPaused || got.PauseReason != PauseReasonUserTakeover || got.Epoch != 1 {
		t.Fatalf("rejected resumes changed state: %#v", got)
	}

	boundary := ctrl.OnActionBoundary("act-1", 2_150_000)
	if !boundary.Interrupted || boundary.Stale || boundary.NextActionID != "" {
		t.Fatalf("boundary = %#v", boundary)
	}
	beforeResume := ctrl.Snapshot()
	if beforeResume.Epoch != 1 || beforeResume.RunningActionID != "" || len(beforeResume.PendingActions) != 0 {
		t.Fatalf("before resume = %#v", beforeResume)
	}

	resumed, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 1, ObservationID: "snap-1"}, 2_200_000)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if !resumed.Accepted || resumed.MediaResumed {
		t.Fatalf("resume transition = %#v", resumed)
	}
	snap := resumed.Snapshot
	if snap.Control != ControlAgent || snap.Execution != ExecutionIdle || snap.PauseReason != PauseReasonNone {
		t.Fatalf("resumed state = %#v", snap)
	}
	if snap.Epoch != 2 || snap.Revision != beforeResume.Revision+1 {
		t.Fatalf("resumed epoch/revision = %d/%d (before rev %d)", snap.Epoch, snap.Revision, beforeResume.Revision)
	}
	if snap.RunningActionID != "" || len(snap.PendingActions) != 0 {
		t.Fatalf("resume replayed or kept actions: %#v", snap)
	}
	if snap.ObservationRequired || snap.FreshObservationID != "snap-1" {
		t.Fatalf("resumed observation state = %#v", snap)
	}
	// Default policy: media is not auto-resumed.
	if !snap.MediaPaused || resumed.MediaResumed {
		t.Fatalf("media auto-resumed: %#v", snap)
	}
	if snap.RegularTakeoverAllowed != true {
		t.Fatalf("resumed takeover guard = %#v", snap)
	}
	if !reflect.DeepEqual(eventTypes(resumed.Events), []string{EventResume}) {
		t.Fatalf("resume events = %v", eventTypes(resumed.Events))
	}
	if resumed.Event.CommandID != "cmd-1" || resumed.Event.Source != "control_resume" || resumed.Event.Epoch != 2 || resumed.Event.Revision != snap.Revision {
		t.Fatalf("resume event = %#v", resumed.Event)
	}
	if len(resumeEvents) != 1 || resumeEvents[0].Type != EventResume {
		t.Fatalf("resume listener events = %#v (no replay action.started expected)", resumeEvents)
	}
	if got := leaseIDsFromLeases(resumed.Released); len(got) != 0 {
		t.Fatalf("resume reported lease releases: %v", got)
	}

	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 2, ObservationID: "snap-1"}, 2_250_000); !errors.Is(err, ErrNotPaused) {
		t.Fatalf("resume while not paused = %v", err)
	}

	// New actions work against the fresh observation only.
	if err := ctrl.QueueAction("act-new", 2_300_000); err != nil {
		t.Fatalf("QueueAction after resume: %v", err)
	}
	if got := ctrl.Snapshot(); got.Execution != ExecutionRunning || got.RunningActionID != "act-new" {
		t.Fatalf("post-resume action state = %#v", got)
	}

	// A later takeover invalidates the old observation again.
	tr2 := ctrl.OnTakeover(TakeoverEvent{Detector: "key_down"}, 2_400_000)
	if !tr2.Accepted || tr2.InterruptedAction != "act-new" {
		t.Fatalf("second takeover = %#v", tr2)
	}
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-2", ExpectedEpoch: 2}, 2_450_000); !errors.Is(err, ErrObservationRequired) {
		t.Fatalf("second resume without fresh observation = %v", err)
	}
	ctrl.OnActionBoundary("act-new", 2_460_000)
	if _, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-2", ExpectedEpoch: 2, ObservationID: "snap-1"}, 2_470_000); !errors.Is(err, ErrObservationRequired) {
		t.Fatalf("resume with observation from before second takeover = %v", err)
	}
	if err := ctrl.RecordObservation("snap-2", 2_500_000); err != nil {
		t.Fatalf("RecordObservation snap-2: %v", err)
	}
	resumed2, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-2", ExpectedEpoch: 2, ObservationID: "snap-2"}, 2_510_000)
	if err != nil {
		t.Fatalf("second Resume: %v", err)
	}
	if resumed2.Snapshot.Epoch != 3 || resumed2.Snapshot.Execution != ExecutionIdle {
		t.Fatalf("second resumed snapshot = %#v", resumed2.Snapshot)
	}
}

func TestControllerMediaPausePolicies(t *testing.T) {
	t.Run("takeover media pause disabled", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{MediaPauseOnTakeover: boolPtr(false)})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if _, err := reg.Acquire(HeldLease{LeaseID: "l1", ActionID: "act-1", Kind: LeaseKindKey, Code: 1}); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		tr := ctrl.OnTakeover(TakeoverEvent{Detector: "key_down"}, 1_300_000)
		if !tr.Accepted || tr.MediaPauseRequested || tr.Snapshot.MediaPaused {
			t.Fatalf("takeover with media pause disabled = %#v", tr)
		}
		if tr.Snapshot.MediaPauseOnTakeover {
			t.Fatalf("policy flag = %#v", tr.Snapshot)
		}
		if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventTakeover}) {
			t.Fatalf("events = %v", eventTypes(tr.Events))
		}
		if len(tr.Released) != 1 || tr.Released[0].LeaseID != "l1" {
			t.Fatalf("leased not released: %#v", tr.Released)
		}
	})

	t.Run("resume media policy enabled", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{MediaResumeOnResume: true})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if tr := ctrl.OnTakeover(TakeoverEvent{Detector: "key_down"}, 1_300_000); !tr.Snapshot.MediaPaused {
			t.Fatalf("default takeover did not pause media: %#v", tr.Snapshot)
		}
		ctrl.OnActionBoundary("act-1", 1_350_000)
		if err := ctrl.RecordObservation("snap-1", 1_400_000); err != nil {
			t.Fatalf("RecordObservation: %v", err)
		}
		resumed, err := ctrl.Resume(ResumeRequest{CommandID: "cmd-1", ExpectedEpoch: 1, ObservationID: "snap-1"}, 1_500_000)
		if err != nil {
			t.Fatalf("Resume: %v", err)
		}
		if !resumed.MediaResumed || resumed.Snapshot.MediaPaused {
			t.Fatalf("media not resumed by policy: %#v", resumed)
		}
		if !reflect.DeepEqual(eventTypes(resumed.Events), []string{EventResume, EventMediaResume}) {
			t.Fatalf("resume events = %v", eventTypes(resumed.Events))
		}
		mediaEv, _ := eventOfType(resumed.Events, EventMediaResume)
		if !mediaEv.MediaResumed {
			t.Fatalf("media.resume event = %#v", mediaEv)
		}
	})

	t.Run("stop media pause policy disabled", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{MediaPauseOnStop: boolPtr(false)})
		if tr := ctrl.OnControlPause(1_300_000); !tr.Accepted || tr.MediaPauseRequested || tr.Snapshot.MediaPaused {
			t.Fatalf("pause with media pause disabled = %#v", tr)
		}
	})
}

func TestControllerStopSourcesUnified(t *testing.T) {
	for _, source := range []StopSource{StopSourceDoubleEsc, StopSourceHotkey, StopSourceStopPill, StopSourceControlStop} {
		t.Run(string(source), func(t *testing.T) {
			ctrl, reg := attachedController(t, ControllerOptions{})
			if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
				t.Fatalf("QueueAction act-1: %v", err)
			}
			if err := ctrl.QueueAction("act-2", 1_200_001); err != nil {
				t.Fatalf("QueueAction act-2: %v", err)
			}
			if _, err := reg.Acquire(HeldLease{LeaseID: "l-key", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41}); err != nil {
				t.Fatalf("Acquire: %v", err)
			}
			before := ctrl.Snapshot()

			var tr Transition
			if source == StopSourceControlStop {
				tr = ctrl.OnControlStop(1_300_000)
			} else {
				var err error
				tr, err = ctrl.OnStop(source, 1_300_000)
				if err != nil {
					t.Fatalf("OnStop(%s): %v", source, err)
				}
			}
			if !tr.Accepted {
				t.Fatalf("stop not accepted: %#v", tr)
			}
			snap := tr.Snapshot
			if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonStop {
				t.Fatalf("stop state = %#v", snap)
			}
			if snap.Epoch != before.Epoch || snap.Revision != before.Revision+1 {
				t.Fatalf("stop epoch/revision = %d/%d (before %d/%d)", snap.Epoch, snap.Revision, before.Epoch, before.Revision)
			}
			if !snap.MediaPaused || !snap.ObservationRequired || snap.FreshObservationID != "" {
				t.Fatalf("stop policy flags = %#v", snap)
			}
			if !reflect.DeepEqual(tr.CancelledPending, []string{"act-2"}) || tr.InterruptedAction != "act-1" {
				t.Fatalf("stop cancellation = %v / %q", tr.CancelledPending, tr.InterruptedAction)
			}
			if got := leaseIDsFromLeases(tr.Released); !reflect.DeepEqual(got, []string{"l-key"}) {
				t.Fatalf("stop released = %v", got)
			}
			if tr.Event.Type != EventStop || tr.Event.Source != string(source) || tr.Event.PauseReason != PauseReasonStop {
				t.Fatalf("stop primary event = %#v", tr.Event)
			}
			if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventStop, EventMediaPause}) {
				t.Fatalf("stop events = %v", eventTypes(tr.Events))
			}
			if summary := reg.Summary(); summary.Held != 0 {
				t.Fatalf("registry after stop = %#v", summary)
			}
		})
	}

	t.Run("invalid source", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{})
		before := ctrl.Snapshot()
		if _, err := ctrl.OnStop(StopSource("bogus"), 1_300_000); !errors.Is(err, ErrInvalidStopSource) {
			t.Fatalf("invalid stop source = %v", err)
		}
		if after := ctrl.Snapshot(); after.Revision != before.Revision || after.Control != ControlAgent {
			t.Fatalf("invalid stop changed state: %#v", after)
		}
	})

	t.Run("stop during awaiting consent invalidates challenge", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if _, err := reg.Acquire(HeldLease{LeaseID: "l-key", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41}); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		if err := ctrl.RequestConsent("consent-stop", 1_250_000); err != nil {
			t.Fatalf("RequestConsent: %v", err)
		}
		tr, err := ctrl.OnStop(StopSourceHotkey, 1_300_000)
		if err != nil || !tr.Accepted {
			t.Fatalf("OnStop during consent = %#v err=%v", tr, err)
		}
		if tr.InvalidatedConsentID != "consent-stop" || tr.Snapshot.PendingConsentID != "" || tr.Snapshot.PauseReason != PauseReasonStop {
			t.Fatalf("stop during consent = %#v", tr)
		}
		if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventStop, EventConsentInvalidated, EventMediaPause}) {
			t.Fatalf("events = %v", eventTypes(tr.Events))
		}
		if _, err := ctrl.ResolveConsent("consent-stop", true, 1_310_000); !errors.Is(err, ErrConsentStale) {
			t.Fatalf("challenge survived stop: %v", err)
		}
	})
}

func TestControllerControlPauseEquivalent(t *testing.T) {
	ctrl, reg := attachedController(t, ControllerOptions{})
	if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
		t.Fatalf("QueueAction act-1: %v", err)
	}
	if err := ctrl.QueueAction("act-2", 1_200_001); err != nil {
		t.Fatalf("QueueAction act-2: %v", err)
	}
	if _, err := reg.Acquire(HeldLease{LeaseID: "l-mod", ActionID: "act-1", Kind: LeaseKindModifier, Code: 0x11}); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if err := ctrl.RequestConsent("consent-pause", 1_250_000); err != nil {
		t.Fatalf("RequestConsent: %v", err)
	}
	before := ctrl.Snapshot()
	tr := ctrl.OnControlPause(1_300_000)
	if !tr.Accepted {
		t.Fatalf("pause not accepted: %#v", tr)
	}
	snap := tr.Snapshot
	if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonUserPause {
		t.Fatalf("pause state = %#v", snap)
	}
	if snap.Epoch != before.Epoch || snap.Revision != before.Revision+1 {
		t.Fatalf("pause epoch/revision = %d/%d before %d/%d", snap.Epoch, snap.Revision, before.Epoch, before.Revision)
	}
	if tr.InvalidatedConsentID != "consent-pause" || !reflect.DeepEqual(tr.CancelledPending, []string{"act-2"}) || tr.InterruptedAction != "act-1" {
		t.Fatalf("pause cleanup = %#v", tr)
	}
	if got := leaseIDsFromLeases(tr.Released); !reflect.DeepEqual(got, []string{"l-mod"}) {
		t.Fatalf("pause released = %v", got)
	}
	if !snap.MediaPaused || !tr.MediaPauseRequested {
		t.Fatalf("pause media = %#v", snap)
	}
	if tr.Event.Type != EventPause || tr.Event.Source != "control_pause" || tr.Event.PauseReason != PauseReasonUserPause {
		t.Fatalf("pause event = %#v", tr.Event)
	}
	if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventPause, EventConsentInvalidated, EventMediaPause}) {
		t.Fatalf("pause events = %v", eventTypes(tr.Events))
	}
}

func TestControllerConsentApprovalDenialAndBoundary(t *testing.T) {
	t.Run("approval restores running state", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if _, err := reg.Acquire(HeldLease{LeaseID: "l1", ActionID: "act-1", Kind: LeaseKindKey, Code: 1}); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		if err := ctrl.RequestConsent("", 1_250_000); !errors.Is(err, ErrConsentInvalid) {
			t.Fatalf("empty consent id = %v", err)
		}
		before := ctrl.Snapshot()
		if err := ctrl.RequestConsent("c1", 1_250_000); err != nil {
			t.Fatalf("RequestConsent: %v", err)
		}
		waiting := ctrl.Snapshot()
		if waiting.Execution != ExecutionAwaitingConsent || waiting.PendingConsentID != "c1" || waiting.Revision != before.Revision+1 {
			t.Fatalf("awaiting consent snapshot = %#v", waiting)
		}
		if err := ctrl.RequestConsent("c2", 1_260_000); !errors.Is(err, ErrConsentPending) {
			t.Fatalf("second consent = %v", err)
		}
		if err := ctrl.QueueAction("act-2", 1_260_000); !errors.Is(err, ErrExecutionState) {
			t.Fatalf("QueueAction while awaiting consent = %v", err)
		}
		tr, err := ctrl.ResolveConsent("c1", true, 1_270_000)
		if err != nil || !tr.Accepted {
			t.Fatalf("ResolveConsent approve = %#v err=%v", tr, err)
		}
		snap := tr.Snapshot
		if snap.Control != ControlAgent || snap.Execution != ExecutionRunning || snap.PendingConsentID != "" {
			t.Fatalf("approved snapshot = %#v", snap)
		}
		if snap.Epoch != 1 || snap.Revision != waiting.Revision+1 || snap.RunningActionID != "act-1" {
			t.Fatalf("approved metadata = %#v", snap)
		}
		if tr.Event.Type != EventConsentResolved || tr.Event.ConsentID != "c1" || tr.Event.ConsentDecision != "approved" {
			t.Fatalf("approved event = %#v", tr.Event)
		}
		if summary := reg.Summary(); summary.Held != 1 {
			t.Fatalf("approval released held input: %#v", summary)
		}
		if _, err := ctrl.ResolveConsent("c1", true, 1_280_000); !errors.Is(err, ErrConsentStale) {
			t.Fatalf("replayed consent = %v", err)
		}
		if _, err := ctrl.ResolveConsent("other", false, 1_280_000); !errors.Is(err, ErrConsentStale) {
			t.Fatalf("unknown consent = %v", err)
		}
	})

	t.Run("approval from idle returns to idle", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{})
		if err := ctrl.RequestConsent("c-idle", 1_200_000); err != nil {
			t.Fatalf("RequestConsent from idle: %v", err)
		}
		tr, err := ctrl.ResolveConsent("c-idle", true, 1_250_000)
		if err != nil || tr.Snapshot.Execution != ExecutionIdle || tr.Snapshot.Control != ControlAgent {
			t.Fatalf("idle approval = %#v err=%v", tr, err)
		}
	})

	t.Run("denial pauses with consent_denied and releases", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction act-1: %v", err)
		}
		if err := ctrl.QueueAction("act-2", 1_200_001); err != nil {
			t.Fatalf("QueueAction act-2: %v", err)
		}
		for _, lease := range []HeldLease{
			{LeaseID: "mod", ActionID: "act-1", Kind: LeaseKindModifier, Code: 0x10},
			{LeaseID: "mouse", ActionID: "act-1", Kind: LeaseKindMouseButton, Code: 0},
		} {
			if _, err := reg.Acquire(lease); err != nil {
				t.Fatalf("Acquire %s: %v", lease.LeaseID, err)
			}
		}
		if err := ctrl.RequestConsent("c-deny", 1_250_000); err != nil {
			t.Fatalf("RequestConsent: %v", err)
		}
		before := ctrl.Snapshot()
		tr, err := ctrl.ResolveConsent("c-deny", false, 1_280_000)
		if err != nil || !tr.Accepted {
			t.Fatalf("ResolveConsent deny = %#v err=%v", tr, err)
		}
		snap := tr.Snapshot
		if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonConsentDenied {
			t.Fatalf("denied state = %#v", snap)
		}
		if snap.PendingConsentID != "" || !snap.ObservationRequired || snap.FreshObservationID != "" {
			t.Fatalf("denied cleanup = %#v", snap)
		}
		if snap.Epoch != before.Epoch || snap.Revision != before.Revision+1 {
			t.Fatalf("denied epoch/revision = %d/%d before %d/%d", snap.Epoch, snap.Revision, before.Epoch, before.Revision)
		}
		if !snap.MediaPaused || !tr.MediaPauseRequested {
			t.Fatalf("denied media = %#v", snap)
		}
		if !reflect.DeepEqual(tr.CancelledPending, []string{"act-2"}) || tr.InterruptedAction != "act-1" {
			t.Fatalf("denied cancellation = %v / %q", tr.CancelledPending, tr.InterruptedAction)
		}
		if got := leaseIDsFromLeases(tr.Released); !reflect.DeepEqual(got, []string{"mouse", "mod"}) {
			t.Fatalf("denied released = %v", got)
		}
		if tr.Event.Type != EventConsentResolved || tr.Event.ConsentID != "c-deny" || tr.Event.ConsentDecision != "denied" || tr.Event.PauseReason != PauseReasonConsentDenied {
			t.Fatalf("denied event = %#v", tr.Event)
		}
		if !reflect.DeepEqual(eventTypes(tr.Events), []string{EventConsentResolved, EventMediaPause}) {
			t.Fatalf("denied events = %v", eventTypes(tr.Events))
		}
		if _, err := ctrl.ResolveConsent("c-deny", true, 1_290_000); !errors.Is(err, ErrConsentStale) {
			t.Fatalf("denied consent replayed = %v", err)
		}
		// Denial still requires boundary + fresh observation before resume.
		ctrl.OnActionBoundary("act-1", 1_300_000)
		if _, err := ctrl.Resume(ResumeRequest{CommandID: "c-resume", ExpectedEpoch: 1}, 1_350_000); !errors.Is(err, ErrObservationRequired) {
			t.Fatalf("resume after denial without observation = %v", err)
		}
		if err := ctrl.RecordObservation("snap-post-deny", 1_400_000); err != nil {
			t.Fatalf("RecordObservation: %v", err)
		}
		resumed, err := ctrl.Resume(ResumeRequest{CommandID: "c-resume", ExpectedEpoch: 1, ObservationID: "snap-post-deny"}, 1_450_000)
		if err != nil {
			t.Fatalf("Resume after denial: %v", err)
		}
		if resumed.Snapshot.Control != ControlAgent || resumed.Snapshot.Execution != ExecutionIdle || len(resumed.Snapshot.PendingActions) != 0 {
			t.Fatalf("resumed after denial = %#v", resumed.Snapshot)
		}
	})

	t.Run("boundary while awaiting consent invalidates pending consent", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if err := ctrl.RequestConsent("c1", 1_250_000); err != nil {
			t.Fatalf("RequestConsent: %v", err)
		}
		boundary := ctrl.OnActionBoundary("act-1", 1_300_000)
		if boundary.Stale || boundary.Completed || !boundary.Interrupted || boundary.InvalidatedConsentID != "c1" {
			t.Fatalf("boundary = %#v", boundary)
		}
		if !reflect.DeepEqual(eventTypes(boundary.Events), []string{EventActionInterrupted, EventConsentInvalidated}) {
			t.Fatalf("boundary events = %v", eventTypes(boundary.Events))
		}
		snap := ctrl.Snapshot()
		if snap.Control != ControlAgent || snap.Execution != ExecutionIdle || snap.PendingConsentID != "" || snap.RunningActionID != "" {
			t.Fatalf("snapshot after boundary = %#v", snap)
		}
		if _, err := ctrl.ResolveConsent("c1", true, 1_310_000); !errors.Is(err, ErrConsentStale) {
			t.Fatalf("consent survived boundary = %v", err)
		}
	})
}

func TestControllerActionQueueAndBoundaries(t *testing.T) {
	ctrl, _ := attachedController(t, ControllerOptions{})
	if err := ctrl.QueueAction("a1", 1_200_000); err != nil {
		t.Fatalf("QueueAction a1: %v", err)
	}
	if err := ctrl.QueueAction("a2", 1_200_001); err != nil {
		t.Fatalf("QueueAction a2: %v", err)
	}
	snap := ctrl.Snapshot()
	if snap.Execution != ExecutionRunning || snap.RunningActionID != "a1" || !reflect.DeepEqual(snap.PendingActions, []string{"a2"}) {
		t.Fatalf("queued snapshot = %#v", snap)
	}

	boundary := ctrl.OnActionBoundary("a1", 1_300_000)
	if boundary.Stale || !boundary.Completed || boundary.Interrupted || boundary.NextActionID != "a2" {
		t.Fatalf("boundary a1 = %#v", boundary)
	}
	if !reflect.DeepEqual(eventTypes(boundary.Events), []string{EventActionCompleted, EventActionStarted}) {
		t.Fatalf("boundary events = %v", eventTypes(boundary.Events))
	}
	snap = ctrl.Snapshot()
	if snap.Execution != ExecutionRunning || snap.RunningActionID != "a2" || len(snap.PendingActions) != 0 {
		t.Fatalf("after a1 boundary = %#v", snap)
	}

	boundary = ctrl.OnActionBoundary("a2", 1_400_000)
	if boundary.Stale || !boundary.Completed || boundary.NextActionID != "" {
		t.Fatalf("boundary a2 = %#v", boundary)
	}
	if !reflect.DeepEqual(eventTypes(boundary.Events), []string{EventActionCompleted, EventExecutionIdle}) {
		t.Fatalf("boundary events = %v", eventTypes(boundary.Events))
	}
	snap = ctrl.Snapshot()
	if snap.Execution != ExecutionIdle || snap.RunningActionID != "" {
		t.Fatalf("after a2 boundary = %#v", snap)
	}
	rev := snap.Revision
	stale := ctrl.OnActionBoundary("a2", 1_500_000)
	if !stale.Stale || stale.Completed || stale.Interrupted || stale.Revision != rev || len(stale.Events) != 0 {
		t.Fatalf("stale boundary = %#v", stale)
	}
	if empty := ctrl.OnActionBoundary("", 1_500_000); !empty.Stale {
		t.Fatalf("empty boundary = %#v", empty)
	}
}

func TestControllerOnActivityIntegration(t *testing.T) {
	t.Run("real activity triggers takeover", func(t *testing.T) {
		ctrl, _ := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		out := ctrl.OnActivity(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: 1_210_000}, 1_210_000)
		if out.Classification.Takeover || out.Suppressed || out.Transition.Accepted {
			t.Fatalf("below-threshold move = %#v", out)
		}
		if got := ctrl.Snapshot(); got.Control != ControlAgent || got.Execution != ExecutionRunning {
			t.Fatalf("below-threshold move changed state: %#v", got)
		}

		out = ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: 1_220_000}, 1_220_000)
		if !out.Classification.Takeover || out.Classification.Trigger != TriggerKeyDown || out.Suppressed {
			t.Fatalf("key activity classification = %#v", out)
		}
		if !out.Transition.Accepted || out.Transition.Event.Type != EventTakeover || out.Transition.Event.Detector != "key_down" {
			t.Fatalf("takeover transition = %#v", out.Transition)
		}
		snap := out.Transition.Snapshot
		if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonUserTakeover {
			t.Fatalf("state after key activity = %#v", snap)
		}
		if out.Transition.InterruptedAction != "act-1" {
			t.Fatalf("interrupted action = %q", out.Transition.InterruptedAction)
		}
	})

	t.Run("regular activity suppressed while awaiting consent but double Esc stops", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if _, err := reg.Acquire(HeldLease{LeaseID: "l1", ActionID: "act-1", Kind: LeaseKindKey, Code: 1}); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		if err := ctrl.RequestConsent("c-1", 1_250_000); err != nil {
			t.Fatalf("RequestConsent: %v", err)
		}
		before := ctrl.Snapshot()
		if before.RegularTakeoverAllowed {
			t.Fatal("regular takeover allowed during awaiting_consent")
		}

		click := ctrl.OnActivity(InputActivity{Kind: ActivityMouseButtonDown, Code: 0, TimestampUs: 1_300_000}, 1_300_000)
		if !click.Classification.Takeover || !click.Suppressed || click.SuppressReason != "awaiting_consent" || click.Transition.Accepted {
			t.Fatalf("click during consent = %#v", click)
		}
		if summary := reg.Summary(); summary.Held != 1 {
			t.Fatalf("suppressed click released input: %#v", summary)
		}
		key := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: 1_310_000}, 1_310_000)
		if !key.Suppressed || key.SuppressReason != "awaiting_consent" || key.Transition.Accepted {
			t.Fatalf("key during consent = %#v", key)
		}

		firstEsc := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: 1_400_000}, 1_400_000)
		if !firstEsc.Classification.Takeover || firstEsc.Classification.Stop || !firstEsc.Suppressed || firstEsc.SuppressReason != "awaiting_consent" {
			t.Fatalf("first Esc during consent = %#v", firstEsc)
		}
		secondEsc := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: 1_400_000 + 999_000}, 1_400_000+999_000)
		if !secondEsc.Classification.Stop || secondEsc.Classification.Takeover || secondEsc.Suppressed {
			t.Fatalf("second Esc during consent = %#v", secondEsc)
		}
		if !secondEsc.Transition.Accepted {
			t.Fatalf("stop not accepted during consent: %#v", secondEsc.Transition)
		}
		snap := secondEsc.Transition.Snapshot
		if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonStop {
			t.Fatalf("state after double Esc stop = %#v", snap)
		}
		if snap.PendingConsentID != "" || secondEsc.Transition.InvalidatedConsentID != "c-1" {
			t.Fatalf("stop did not invalidate consent: %#v / %#v", snap, secondEsc.Transition)
		}
		if !reflect.DeepEqual(eventTypes(secondEsc.Transition.Events), []string{EventStop, EventConsentInvalidated, EventMediaPause}) {
			t.Fatalf("stop events = %v", eventTypes(secondEsc.Transition.Events))
		}
		if summary := reg.Summary(); summary.Held != 0 {
			t.Fatalf("stop did not release held input: %#v", summary)
		}

		// Once control is user, ongoing physical activity is suppressed.
		after := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: 0x42, TimestampUs: 1_500_000}, 1_500_000)
		if !after.Suppressed || after.SuppressReason != "control_not_agent" || after.Transition.Accepted {
			t.Fatalf("activity after stop = %#v", after)
		}
	})

	t.Run("agent running double Esc stops", func(t *testing.T) {
		ctrl, reg := attachedController(t, ControllerOptions{})
		if err := ctrl.QueueAction("act-1", 1_200_000); err != nil {
			t.Fatalf("QueueAction: %v", err)
		}
		if _, err := reg.Acquire(HeldLease{LeaseID: "l1", ActionID: "act-1", Kind: LeaseKindKey, Code: 1}); err != nil {
			t.Fatalf("Acquire: %v", err)
		}

		first := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: 1_400_000}, 1_400_000)
		if first.Classification.Stop || !first.Classification.Takeover {
			t.Fatalf("first Esc classification = %#v", first.Classification)
		}
		if !first.Transition.Accepted || first.Transition.Event.Type != EventTakeover {
			t.Fatalf("first Esc transition = %#v", first.Transition)
		}
		if snap := first.Transition.Snapshot; snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonUserTakeover {
			t.Fatalf("state after first Esc = %#v", snap)
		}

		second := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: 1_400_000 + 400_000}, 1_400_000+400_000)
		if !second.Classification.Stop || second.Classification.Takeover || second.Classification.Trigger != TriggerDoubleEscStop {
			t.Fatalf("second Esc classification = %#v", second.Classification)
		}
		if !second.Transition.Accepted || second.Transition.Event.Type != EventStop || second.Transition.Event.Source != string(StopSourceDoubleEsc) {
			t.Fatalf("second Esc transition = %#v", second.Transition)
		}
		if snap := second.Transition.Snapshot; snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonStop {
			t.Fatalf("state after double Esc = %#v", snap)
		}
		if second.Transition.InterruptedAction != "act-1" {
			t.Fatalf("interrupted action = %q", second.Transition.InterruptedAction)
		}
		if summary := reg.Summary(); summary.Held != 0 {
			t.Fatalf("double Esc stop did not release held input: %#v", summary)
		}

		// Stop clears the double-Esc sequence: the next Esc starts fresh.
		third := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: 1_900_000}, 1_900_000)
		if third.Classification.Stop || !third.Classification.Takeover {
			t.Fatalf("Esc after stop classification = %#v", third.Classification)
		}
	})

	t.Run("activity while detached is suppressed", func(t *testing.T) {
		ctrl := NewController(nil, ControllerOptions{})
		out := ctrl.OnActivity(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: 1_000_000}, 1_000_000)
		if !out.Classification.Takeover || !out.Suppressed || out.SuppressReason != "not_attached" || out.Transition.Accepted {
			t.Fatalf("detached activity = %#v", out)
		}
		if got := ctrl.Snapshot(); got.Control != ControlNone || got.Revision != 0 {
			t.Fatalf("detached activity changed state: %#v", got)
		}
	})
}

func TestControllerReleaseAttemptReportsFailedAndUnknown(t *testing.T) {
	failRelease := true
	var attempted []string
	opts := ControllerOptions{
		ReleaseAttempt: func(lease HeldLease) error {
			attempted = append(attempted, lease.LeaseID)
			if !failRelease {
				return nil
			}
			switch lease.LeaseID {
			case "key-a":
				return errors.New("physical release failed")
			case "mod-ctrl":
				return fmt.Errorf("probe unanswered: %w", ErrUnknownReleaseState)
			}
			return nil
		},
	}
	ctrl, reg := attachedController(t, opts)
	for _, lease := range []HeldLease{
		{LeaseID: "mod-ctrl", ActionID: "act-1", Kind: LeaseKindModifier, Code: 0x11},
		{LeaseID: "key-a", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41},
		{LeaseID: "mouse-left", ActionID: "act-1", Kind: LeaseKindMouseButton, Code: 0},
	} {
		if _, err := reg.Acquire(lease); err != nil {
			t.Fatalf("Acquire %s: %v", lease.LeaseID, err)
		}
	}

	tr := ctrl.OnControlPause(1_500_000)
	if !tr.Accepted || tr.Event.Type != EventPause {
		t.Fatalf("pause transition = %#v", tr)
	}
	if got := leaseIDs(tr.Released); !reflect.DeepEqual(got, []string{"mouse-left"}) {
		t.Fatalf("released = %v, want [mouse-left]", got)
	}
	if got := leaseIDs(tr.Failed); !reflect.DeepEqual(got, []string{"key-a"}) {
		t.Fatalf("failed = %v, want [key-a]", got)
	}
	if got := leaseIDs(tr.Unknown); !reflect.DeepEqual(got, []string{"mod-ctrl"}) {
		t.Fatalf("unknown = %v, want [mod-ctrl]", got)
	}
	if !reflect.DeepEqual(attempted, []string{"mouse-left", "key-a", "mod-ctrl"}) {
		t.Fatalf("release attempts = %v, want documented order", attempted)
	}
	for _, id := range []string{"key-a", "mod-ctrl"} {
		lease, ok := reg.Get(id)
		if !ok || lease.State != LeaseStateFailed {
			t.Fatalf("lease %s after failed release = %#v, %v; want active failed", id, lease, ok)
		}
	}
	if summary := reg.Summary(); summary.Failed != 2 || len(summary.Active) != 2 || summary.Released != 1 {
		t.Fatalf("registry summary after failed release = %#v", summary)
	}
	if _, err := reg.Acquire(HeldLease{LeaseID: "key-a-retry", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41}); !errors.Is(err, ErrInputAlreadyHeld) {
		t.Fatalf("failed lease freed kind/code: err = %v, want ErrInputAlreadyHeld", err)
	}

	// A later release attempt succeeds and retries the failed/unknown leases.
	failRelease = false
	attempted = nil
	tr = ctrl.OnControlPause(1_600_000)
	if len(tr.Failed) != 0 || len(tr.Unknown) != 0 {
		t.Fatalf("retry still reported failures: failed=%v unknown=%v", leaseIDs(tr.Failed), leaseIDs(tr.Unknown))
	}
	if got := leaseIDs(tr.Released); !reflect.DeepEqual(got, []string{"key-a", "mod-ctrl"}) {
		t.Fatalf("retry released = %v, want [key-a mod-ctrl]", got)
	}
	if summary := reg.Summary(); summary.Failed != 0 || summary.Held != 0 || len(summary.Active) != 0 || summary.Released != 3 {
		t.Fatalf("registry summary after retry = %#v", summary)
	}
	if _, err := reg.Acquire(HeldLease{LeaseID: "key-a-retry", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x41}); err != nil {
		t.Fatalf("released lease still blocked kind/code: %v", err)
	}
}

func TestControllerConcurrentSafety(t *testing.T) {
	ctrl, reg := attachedController(t, ControllerOptions{})
	if err := ctrl.QueueAction("act-0", 1_200_000); err != nil {
		t.Fatalf("QueueAction: %v", err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				ts := int64(2_000_000 + g*1_000_000 + i*1_000)
				switch g {
				case 0:
					_ = ctrl.OnActivity(InputActivity{Kind: ActivityMouseMove, DX: 5, TimestampUs: ts}, ts)
				case 1:
					_ = ctrl.RecordObservation(fmt.Sprintf("snap-%d-%d", g, i), ts)
				case 2:
					_ = ctrl.OnControlPause(ts)
				case 3:
					_ = ctrl.OnControlStop(ts)
				case 4:
					_ = ctrl.Snapshot()
					_ = ctrl.RegularTakeoverAllowed()
					_ = reg.Summary()
				case 5:
					snap := ctrl.Snapshot()
					_, _ = ctrl.Resume(ResumeRequest{
						CommandID:     fmt.Sprintf("cmd-%d-%d", g, i),
						ExpectedEpoch: snap.Epoch,
						ObservationID: snap.FreshObservationID,
					}, ts)
				case 6:
					id := fmt.Sprintf("lease-%d-%d", g, i)
					if _, err := reg.Acquire(HeldLease{LeaseID: id, ActionID: "act-0", Kind: LeaseKindKey, Code: i, AcquiredAtUs: ts}); err == nil {
						_, _, _ = reg.Release(id)
					}
				default:
					id := fmt.Sprintf("act-%d-%d", g, i)
					_ = ctrl.QueueAction(id, ts)
					_ = ctrl.OnActionBoundary(id, ts)
				}
			}
		}(g)
	}
	wg.Wait()

	// Final state is coherent and a stop drains everything.
	tr := ctrl.OnControlStop(500_000_000)
	if !tr.Accepted {
		t.Fatalf("final stop not accepted: %#v", tr)
	}
	snap := ctrl.Snapshot()
	if snap.Control != ControlUser || snap.Execution != ExecutionPaused || snap.PauseReason != PauseReasonStop {
		t.Fatalf("final snapshot = %#v", snap)
	}
	if snap.PendingConsentID != "" || len(snap.PendingActions) != 0 || snap.ObservationRequired != true {
		t.Fatalf("final cleanup = %#v", snap)
	}
	if summary := reg.Summary(); summary.Held != 0 || summary.Releasing != 0 || summary.Failed != 0 || len(summary.Active) != 0 {
		t.Fatalf("final registry = %#v", summary)
	}
}
