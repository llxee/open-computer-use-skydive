package agentbackend

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestActionFingerprintIgnoresSnapshotID(t *testing.T) {
	base := Action{
		Type:   ActionPressKey,
		Target: map[string]any{"kind": "focused", "snapshotId": "snap_1"},
		Params: map[string]any{"method": "auto", "key": "enter"},
	}
	nextSnapshot := Action{
		Type:   ActionPressKey,
		Target: map[string]any{"kind": "focused", "snapshotId": "snap_2"},
		Params: map[string]any{"method": "auto", "key": "enter"},
	}
	omittedSnapshot := Action{
		Type:   ActionPressKey,
		Target: map[string]any{"kind": "focused"},
		Params: map[string]any{"method": "auto", "key": "enter"},
	}
	baseFingerprint := actionFingerprint(base)
	if baseFingerprint != actionFingerprint(nextSnapshot) {
		t.Fatal("changed target.snapshotId must not change action fingerprint")
	}
	if baseFingerprint != actionFingerprint(omittedSnapshot) {
		t.Fatal("omitted target.snapshotId must not change action fingerprint")
	}
	if got, _ := base.Target["snapshotId"].(string); got != "snap_1" {
		t.Fatalf("fingerprint mutated target.snapshotId = %q", got)
	}

	changedParams := Action{
		Type:   ActionPressKey,
		Target: map[string]any{"kind": "focused", "snapshotId": "snap_1"},
		Params: map[string]any{"method": "auto", "key": "esc"},
	}
	if baseFingerprint == actionFingerprint(changedParams) {
		t.Fatal("different action params must produce different fingerprints")
	}

	pointA := Action{
		Type:   ActionClick,
		Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_1", "x": 10, "y": 20},
		Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	pointB := Action{
		Type:   ActionClick,
		Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_2", "x": 10, "y": 20},
		Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	if actionFingerprint(pointA) != actionFingerprint(pointB) {
		t.Fatal("changed snapshot ID must not change desktopPoint fingerprint")
	}
	pointMoved := Action{
		Type:   ActionClick,
		Target: map[string]any{"kind": "desktopPoint", "snapshotId": "snap_1", "x": 11, "y": 20},
		Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
	}
	if actionFingerprint(pointA) == actionFingerprint(pointMoved) {
		t.Fatal("different target coordinates must produce different fingerprints")
	}
}

func loopTestLatestSnapshot(req ProviderRequest) string {
	for i := len(req.Context) - 1; i >= 0; i-- {
		if req.Context[i].Kind == ContextObservation && req.Context[i].Observation != nil {
			return req.Context[i].Observation.SnapshotID
		}
	}
	return ""
}

func newNativeLoopGuardTestBackend(t *testing.T, configure func(*Options, *fakeAdapter, *fakeProvider, *framePushResultAdapter)) (*Backend, *fakeAdapter, *fakeProvider, <-chan TurnResult) {
	t.Helper()
	wrapper := &framePushResultAdapter{}
	var guardMu sync.Mutex
	guardCalls := 0
	return newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		wrapper.fakeAdapter = a
		o.Adapter = wrapper
		o.NativeInput = true
		o.FramePush = FramePushPolicy{Mode: FramePushLatest}
		wrapper.resultFn = func(context.Context, ImageRequest, int) (ImageResult, error) {
			guardMu.Lock()
			guardCalls++
			call := guardCalls
			guardMu.Unlock()
			return ImageResult{
				Images: []ImageRef{{FrameID: uint64(call), Data: []byte("frame"), Format: "jpeg"}},
				InputGuard: &Observation{
					Scope:      "desktop",
					SnapshotID: fmt.Sprintf("snap_%d", call),
					Desktop:    &ObservationDesktop{},
				},
			}, nil
		}
		configure(o, a, p, wrapper)
	})
}

func TestRepeatedFocusedKeyAcrossChangedSnapshotsHitsLoopGuard(t *testing.T) {
	b, adapter, provider, results := newNativeLoopGuardTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider, _ *framePushResultAdapter) {
		o.MaxRepeatedActions = 2
		p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			snapshotID := loopTestLatestSnapshot(req)
			if snapshotID == "" {
				t.Errorf("provider call %d missing observation snapshot", call)
			}
			return ProviderTurn{Action: &Action{
				Type:   ActionPressKey,
				Target: map[string]any{"kind": "focused", "snapshotId": snapshotID},
				Params: map[string]any{"method": "auto", "key": "enter"},
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "press enter repeatedly"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "loop guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", provider.callCount())
	}
	actions := adapter.snapshotCalls().actions
	if len(actions) != 2 {
		t.Fatalf("submitted actions = %d, want 2", len(actions))
	}
	for i, wantSnapshot := range []string{"snap_1", "snap_2"} {
		if got, _ := actions[i].Target["snapshotId"].(string); got != wantSnapshot {
			t.Fatalf("action %d target.snapshotId = %q, want current runtime snapshot %q", i, got, wantSnapshot)
		}
	}
}

func TestFailedNotStartedActionGuardStopsUnchangedRepeat(t *testing.T) {
	t.Run("repeated win+r across changed snapshots stops after two stale failures before third dispatch", func(t *testing.T) {
		b, adapter, provider, results := newNativeLoopGuardTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider, _ *framePushResultAdapter) {
			a.submitFn = func(_ context.Context, action Action, call int) (ActionResult, error) {
				if call < 2 {
					return ActionResult{
						ActionID:     action.ID,
						Status:       ActionStatusFailed,
						Delivery:     DeliveryNotStarted,
						ErrorCode:    "action/stale_target",
						ErrorMessage: "Target is stale",
					}, nil
				}
				return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
			}
			p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if call > 2 {
					t.Errorf("unexpected provider call %d after unchanged failed action was blocked", call)
				}
				return ProviderTurn{Action: &Action{
					Type:   ActionPressKey,
					Target: map[string]any{"kind": "focused", "snapshotId": loopTestLatestSnapshot(req)},
					Params: map[string]any{"method": "auto", "key": "win+r"},
				}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "open app via Run"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "failed action loop guard", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if res.Error == nil || res.Error.Code != CodeLoopGuard {
			t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
		}
		if !strings.Contains(res.Error.Message, "not_started") || !strings.Contains(res.Error.Message, "unchanged") {
			t.Fatalf("loop guard message is not clear: %q", res.Error.Message)
		}
		if provider.callCount() != 3 {
			t.Fatalf("provider calls = %d, want 3", provider.callCount())
		}
		actions := adapter.snapshotCalls().actions
		if len(actions) != 2 {
			t.Fatalf("submitted actions = %d, want 2 (one stale retry allowed, third blocked)", len(actions))
		}
		for i, want := range []string{"snap_1", "snap_2"} {
			if got, _ := actions[i].Target["snapshotId"].(string); got != want {
				t.Fatalf("action %d target.snapshotId = %q, want %q", i, got, want)
			}
		}
	})

	t.Run("delivered changed action clears stale failure count", func(t *testing.T) {
		b, adapter, provider, results := newNativeLoopGuardTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider, _ *framePushResultAdapter) {
			a.submitFn = func(_ context.Context, action Action, call int) (ActionResult, error) {
				if call == 0 {
					return ActionResult{
						ActionID:  action.ID,
						Status:    ActionStatusFailed,
						Delivery:  DeliveryNotStarted,
						ErrorCode: "action/stale_target",
					}, nil
				}
				return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
			}
			p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0, 2:
					return ProviderTurn{Action: &Action{
						Type:   ActionPressKey,
						Target: map[string]any{"kind": "focused", "snapshotId": loopTestLatestSnapshot(req)},
						Params: map[string]any{"method": "auto", "key": "win+r"},
					}}, nil
				case 1:
					return ProviderTurn{Action: &Action{
						Type:   ActionWait,
						Params: map[string]any{"durationMs": float64(100)},
					}}, nil
				default:
					return ProviderTurn{FinalAnswer: "retried after wait"}, nil
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "open app via Run after wait"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed after changed action reset", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "retried after wait" {
			t.Fatalf("final answer = %q", res.FinalAnswer)
		}
		if provider.callCount() != 4 {
			t.Fatalf("provider calls = %d, want 4", provider.callCount())
		}
		if actions := adapter.snapshotCalls().actions; len(actions) != 3 {
			t.Fatalf("submitted actions = %d, want 3", len(actions))
		}
	})

	t.Run("changed action is allowed after failed not_started action", func(t *testing.T) {
		b, adapter, provider, results := newNativeLoopGuardTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider, _ *framePushResultAdapter) {
			a.submitFn = func(_ context.Context, action Action, call int) (ActionResult, error) {
				if call == 0 {
					return ActionResult{
						ActionID:  action.ID,
						Status:    ActionStatusFailed,
						Delivery:  DeliveryNotStarted,
						ErrorCode: "action/stale_target",
					}, nil
				}
				return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
			}
			p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{Action: &Action{
						Type:   ActionPressKey,
						Target: map[string]any{"kind": "focused", "snapshotId": loopTestLatestSnapshot(req)},
						Params: map[string]any{"method": "auto", "key": "win+r"},
					}}, nil
				case 1:
					return ProviderTurn{Action: &Action{
						Type:   ActionPressKey,
						Target: map[string]any{"kind": "focused", "snapshotId": loopTestLatestSnapshot(req)},
						Params: map[string]any{"method": "auto", "key": "enter"},
					}}, nil
				default:
					return ProviderTurn{FinalAnswer: "adapted after failure"}, nil
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "open app via Run"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed after changed action", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "adapted after failure" {
			t.Fatalf("final answer = %q", res.FinalAnswer)
		}
		if provider.callCount() != 3 {
			t.Fatalf("provider calls = %d, want 3", provider.callCount())
		}
		actions := adapter.snapshotCalls().actions
		if len(actions) != 2 {
			t.Fatalf("submitted actions = %d, want 2", len(actions))
		}
		if got, _ := actions[1].Params["key"].(string); got != "enter" {
			t.Fatalf("second action key = %q, want enter", got)
		}
	})
}
