package agentbackend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func guardDesktopObservation(observeCall int) Observation {
	return Observation{
		SnapshotID:          fmt.Sprintf("snap_%d", observeCall+1),
		ObservationRevision: int64(observeCall + 1),
		GeometryRevision:    7,
		ObservedAt:          time.Unix(1700000000+int64(observeCall), 0).UTC(),
		Scope:               "desktop",
		Desktop: &ObservationDesktop{
			VirtualScreen: ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
			ForegroundWindow: &ObservationWindow{
				WindowID: 100, PID: 42, ProcessName: "explorer", WindowClass: "CabinetWClass",
				Bounds: &ObservationRect{X: 0, Y: 0, Width: 800, Height: 600}, Foreground: true,
			},
			Windows: []ObservationWindow{
				{
					WindowID: 900, PID: 42, ProcessName: "explorer", WindowClass: "Shell_TrayWnd",
					Bounds: &ObservationRect{X: 0, Y: 1020, Width: 1920, Height: 60}, HasTaskbar: true, ShellRole: "taskbar",
				},
				{
					WindowID: 100, PID: 42, ProcessName: "explorer", WindowClass: "CabinetWClass",
					Bounds: &ObservationRect{X: 0, Y: 0, Width: 800, Height: 600}, Foreground: true,
				},
			},
		},
		Elements: []ObservationElement{
			{
				Index: 2, WindowID: 900, RuntimeID: []string{"42", "7", "1"},
				ControlType: "Button", AutomationID: "StartButton", NameDigest: "digest-start", Name: "Start",
				Frame: &ObservationRect{X: 10, Y: 1030, Width: 40, Height: 40},
			},
		},
	}
}

func guardDesktopPointClick(snapshotID string, x, y, waitMs int) *Action {
	return &Action{
		Type: ActionClick,
		Target: map[string]any{
			"kind": "desktopPoint", "snapshotId": snapshotID, "x": x, "y": y,
		},
		Params: map[string]any{
			"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": waitMs,
		},
	}
}

func guardDesktopElementClick(snapshotID string, elementIndex, waitMs int) *Action {
	return &Action{
		Type: ActionClick,
		Target: map[string]any{
			"kind": "desktopElement", "snapshotId": snapshotID, "elementIndex": elementIndex,
		},
		Params: map[string]any{
			"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": waitMs,
		},
	}
}

func guardStaleResult(action Action) ActionResult {
	return ActionResult{
		ActionID: action.ID, Status: ActionStatusFailed, Delivery: DeliveryNotStarted,
		ErrorCode: "action/stale_target", ErrorMessage: "Target element identity changed",
	}
}

func guardNoWindowResult(action Action, status string) ActionResult {
	return ActionResult{
		ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered,
		WindowDiscovery: &WindowDiscovery{Status: status, WaitedMs: 5000},
	}
}

func guardSuccessResult(action Action) ActionResult {
	return ActionResult{
		ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered,
		WindowDiscovery: &WindowDiscovery{Status: "window_found", WindowFound: true, NewWindow: true},
	}
}

func TestDesktopClickGuardBlocksRepeatedStaleTargetSingle(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return guardDesktopObservation(call), nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return guardStaleResult(action), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call > 2 {
				t.Errorf("provider called after desktop click guard should have stopped the turn: call=%d", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
			// snapshotId and waitForWindowMs change every step and must not evade
			// the unchanged-target guard.
			return ProviderTurn{Action: &Action{
				Type: ActionClick,
				Target: map[string]any{
					"kind": "desktopElement", "snapshotId": fmt.Sprintf("snap_%d", call+1), "elementIndex": 2,
				},
				Params: map[string]any{
					"method": "auto", "button": "left", "clickCount": 1, "waitForWindowMs": int64(1000 + call),
				},
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "open start"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "desktop click guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if !strings.Contains(res.Error.Message, "desktop click") || !strings.Contains(res.Error.Message, "no progress") {
		t.Fatalf("loop guard message is not clear: %q", res.Error.Message)
	}
	if snap := b.Status(); snap.LastError == nil || snap.LastError.Code != string(CodeLoopGuard) {
		t.Fatalf("last error = %+v, want %s", snap.LastError, CodeLoopGuard)
	}
	if provider.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2 (third click blocked before dispatch)", got)
	}
}

func TestDesktopClickGuardBlocksRepeatedNoWindowSinglePoint(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return guardDesktopObservation(call), nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			status := "timed_out"
			if call == 1 {
				status = "no_window_observed"
			}
			return guardNoWindowResult(action, status), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call > 2 {
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
			return ProviderTurn{Action: guardDesktopPointClick(
				fmt.Sprintf("snap_%d", call+1), 400, 300, 1000+call*500,
			)}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click the desktop point"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "desktop point guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 3 || len(adapter.snapshotCalls().actions) != 2 {
		t.Fatalf("provider calls=%d actions=%d, want 3/2", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
}

func TestDesktopClickGuardBatchStopsBeforeDispatch(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return guardDesktopObservation(call), nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return guardNoWindowResult(action, "no_window_observed"), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call != 0 {
				t.Errorf("unexpected provider call %d after blocked batch", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
			return ProviderTurn{Actions: []Action{
				*guardDesktopPointClick("snap_1", 400, 300, 1000),
				*guardDesktopPointClick("snap_1", 400, 300, 2000),
				*guardDesktopPointClick("snap_1", 400, 300, 3000),
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "batch desktop points"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "batch desktop guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2 (third batch click blocked before StateActing)", got)
	}
}

func TestDesktopClickGuardAllowsChangedTargetRecovery(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			obs := guardDesktopObservation(call)
			if call >= 2 {
				// The target element moved and the foreground/window context changed.
				obs.Elements[0].Frame = &ObservationRect{X: 60, Y: 1030, Width: 40, Height: 40}
				obs.Elements[0].RuntimeID = []string{"42", "8", "1"}
				obs.Desktop.ForegroundWindow.WindowID = 101
				obs.Desktop.ForegroundWindow.Bounds = &ObservationRect{X: 50, Y: 50, Width: 900, Height: 700}
			}
			return obs, nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			if call < 2 {
				return guardStaleResult(action), nil
			}
			return guardSuccessResult(action), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0, 1, 2:
				return ProviderTurn{Action: guardDesktopElementClick(
					fmt.Sprintf("snap_%d", call+1), 2, 1000+call,
				)}, nil
			case 3:
				return ProviderTurn{FinalAnswer: "recovered on changed target"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "recover after target change"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "recovered on changed target" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if provider.callCount() != 4 {
		t.Fatalf("provider calls = %d, want 4", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 3 {
		t.Fatalf("submitted actions = %d, want 3 (changed target allowed after 2 failures)", got)
	}
}

func TestDesktopClickGuardWaitIsNotProgress(t *testing.T) {
	var guard desktopClickGuard
	obs := guardDesktopObservation(0)
	click := *guardDesktopElementClick("snap_1", 2, 0)
	for i := 0; i < 2; i++ {
		guard.record(click, &obs, guardStaleResult(click))
		wait := Action{Type: ActionWait}
		guard.record(wait, &obs, guardSuccessResult(wait))
	}
	if !guard.blocked(click, &obs) {
		t.Fatal("wait steps must not allow another ineffective click")
	}
}

func TestDesktopClickGuardSuccessResetsFailureStreak(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return guardDesktopObservation(call), nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			if call == 1 {
				return guardSuccessResult(action), nil
			}
			return guardStaleResult(action), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call > 4 {
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
			return ProviderTurn{Action: guardDesktopElementClick(
				fmt.Sprintf("snap_%d", call+1), 2, 1000+call,
			)}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "success resets failures"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "guard failure after reset", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 5 || len(adapter.snapshotCalls().actions) != 4 {
		t.Fatalf("provider calls=%d actions=%d, want 5/4", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
}

func TestDesktopClickGuardIgnoresInterveningToolErrorAndImages(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return guardDesktopObservation(call), nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return guardStaleResult(action), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Action: guardDesktopElementClick("snap_1", 2, 1000)}, nil
			case 1:
				return ProviderTurn{Action: guardDesktopElementClick("snap_2", 2, 2000)}, nil
			case 2:
				return ProviderTurn{RequestImages: &ImageRequest{Kind: ImageLatest}}, nil
			case 3:
				return ProviderTurn{ToolError: &ToolError{Tool: "show_overlay", Message: "invalid args"}}, nil
			case 4:
				return ProviderTurn{Action: guardDesktopElementClick("snap_3", 2, 3000)}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "do not count tool errors or images as progress"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "desktop guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 5 {
		t.Fatalf("provider calls = %d, want 5", provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2", got)
	}
}

func TestRepeatedToolErrorGuard(t *testing.T) {
	t.Run("bounds consecutive tool errors", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxSteps = 0
			o.MaxRepeatedActions = 2
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				return ProviderTurn{ToolError: &ToolError{
					Tool:    "show_overlay",
					Message: fmt.Sprintf("invalid args %d", call),
				}}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "show instructions"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "tool error loop guard failure", func(res TurnResult) bool {
			return res.Status == TurnStatusFailed
		})
		if res.Error == nil || res.Error.Code != CodeLoopGuard {
			t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
		}
		if !strings.Contains(res.Error.Message, "tool errors") {
			t.Fatalf("loop guard message is not clear: %q", res.Error.Message)
		}
		if provider.callCount() != 3 {
			t.Fatalf("provider calls = %d, want 3", provider.callCount())
		}
		if got := len(adapter.snapshotCalls().actions); got != 0 {
			t.Fatalf("submitted actions = %d, want 0", got)
		}
	})

	t.Run("non-tool-error resets streak", func(t *testing.T) {
		b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.MaxRepeatedActions = 1
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				if call == 0 {
					return ProviderTurn{ToolError: &ToolError{Tool: "show_overlay", Message: "invalid args"}}, nil
				}
				return ProviderTurn{FinalAnswer: "recovered"}, nil
			}
		})
		if err := b.SubmitInput(context.Background(), "recover from tool error"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "recovered" || provider.callCount() != 2 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
	})
}
