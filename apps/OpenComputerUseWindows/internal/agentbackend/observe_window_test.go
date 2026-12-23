package agentbackend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func observeSelRect(x, y, w, h int) *ObservationRect {
	return &ObservationRect{X: x, Y: y, Width: w, Height: h}
}

func observeSelNormalWindow(id int64) ObservationWindow {
	return ObservationWindow{
		WindowID: id, PID: 42, ProcessName: "chrome", WindowClass: "Chrome_WidgetWin_1",
		Bounds: observeSelRect(100, 100, 800, 600), ShellRole: "window", Enabled: true,
	}
}

func observeSelDesktopObs(observeCall int) Observation {
	normal := observeSelNormalWindow(200)
	fg := observeSelNormalWindow(200)
	fg.Foreground = true
	minimized := observeSelNormalWindow(300)
	minimized.Minimized = true
	missingPID := observeSelNormalWindow(301)
	missingPID.PID = 0
	missingBounds := observeSelNormalWindow(302)
	missingBounds.Bounds = nil
	shell := observeSelNormalWindow(303)
	shell.ProcessName = "shellexperiencehost"
	shell.ShellRole = "shell"
	taskbar := observeSelNormalWindow(900)
	taskbar.ProcessName = "explorer"
	taskbar.WindowClass = "Shell_TrayWnd"
	taskbar.ShellRole = "taskbar"
	taskbar.HasTaskbar = true
	taskbar.Bounds = observeSelRect(0, 1020, 1920, 60)
	desktop := observeSelNormalWindow(910)
	desktop.ProcessName = "explorer"
	desktop.WindowClass = "Progman"
	desktop.ShellRole = "desktop"
	zeroBounds := observeSelNormalWindow(305)
	zeroBounds.Bounds = observeSelRect(0, 0, 0, 0)
	hasTaskbar := observeSelNormalWindow(306)
	hasTaskbar.HasTaskbar = true
	offscreen := observeSelNormalWindow(304)
	offscreen.Bounds = observeSelRect(4000, 4000, 300, 300)
	return Observation{
		SnapshotID:          fmt.Sprintf("snap_%d", observeCall+1),
		ObservationRevision: int64(observeCall + 1),
		GeometryRevision:    1,
		ObservedAt:          time.Unix(1700000000+int64(observeCall), 0).UTC(),
		Scope:               "desktop",
		Desktop: &ObservationDesktop{
			VirtualScreen:    ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
			ForegroundWindow: &fg,
			Windows: []ObservationWindow{
				normal, taskbar, desktop, shell, minimized, missingPID, missingBounds, zeroBounds, hasTaskbar, offscreen,
			},
		},
		Text: "desktop observation",
	}
}

func observeSelWindowObs(observeCall int, windowID int64) Observation {
	return Observation{
		SnapshotID:          fmt.Sprintf("snap_%d", observeCall+1),
		ObservationRevision: int64(observeCall + 1),
		GeometryRevision:    1,
		ObservedAt:          time.Unix(1700000000+int64(observeCall), 0).UTC(),
		Scope:               "window",
		WindowID:            windowID,
		Text:                "window observation",
		Elements: []ObservationElement{
			{
				Index: 0, WindowID: windowID, ControlType: "Edit", AutomationID: "AddressBar",
				NameDigest: "digest", Name: "Address", Frame: observeSelRect(200, 130, 500, 32),
			},
		},
	}
}

func TestObserveWindowSelectsExplicitWindowObservation(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return observeSelDesktopObs(call), nil
			}
			return observeSelWindowObs(call, 200), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
			case 1:
				if !contextContainsObservation(req, "snap_2") {
					t.Errorf("window provider request missing window observation: %+v", req.Context)
				}
				if lastFramePushItem(req) == nil {
					t.Errorf("window observation lost automatic image handling: %+v", req.Context)
				}
				return ProviderTurn{Action: mixedElementClick("snap_2", 0, 1000)}, nil
			case 2:
				if !contextContainsObservation(req, "snap_3") {
					t.Errorf("action refresh missing refreshed window observation: %+v", req.Context)
				}
				return ProviderTurn{FinalAnswer: "window inspected"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "open docs in browser"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "window inspected" || provider.callCount() != 3 {
		t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
	}
	calls := adapter.snapshotCalls()
	if len(calls.observes) != 3 {
		t.Fatalf("observe calls = %d, want 3: %+v", len(calls.observes), calls.observes)
	}
	if calls.observes[0].Scope != "" || calls.observes[0].WindowID != 0 || calls.observes[0].IncludeImage {
		t.Fatalf("initial observation request = %+v", calls.observes[0])
	}
	for i, req := range calls.observes[1:] {
		if req.Scope != "window" || req.WindowID != 200 || req.IncludeImage {
			t.Errorf("window observation request %d = %+v", i+1, req)
		}
	}
	if len(calls.actions) != 1 || calls.actions[0].Type != ActionClick {
		t.Fatalf("submitted actions = %+v, want only the explicit provider action", calls.actions)
	}
	if len(calls.images) < 3 {
		t.Fatalf("automatic frame image pulls = %d, want push on every observation", len(calls.images))
	}
	if res.Metrics == nil || len(res.Metrics.ProviderSteps) != 3 || res.Metrics.ProviderSteps[0].Kind != "observe_window" {
		t.Fatalf("provider step metrics = %+v", res.Metrics)
	}
}

func TestObserveWindowInvalidSelectorsReturnToolError(t *testing.T) {
	baseLatest := func() Observation { return observeSelDesktopObs(0) }
	cases := []struct {
		name     string
		selector ObserveWindowRequest
		latest   func() Observation
	}{
		{name: "missing snapshot", selector: ObserveWindowRequest{WindowID: 200}, latest: baseLatest},
		{name: "stale snapshot", selector: ObserveWindowRequest{SnapshotID: "snap_other", WindowID: 200}, latest: baseLatest},
		{name: "zero window", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 0}, latest: baseLatest},
		{name: "negative window", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: -1}, latest: baseLatest},
		{name: "not listed", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 999}, latest: baseLatest},
		{name: "taskbar shell", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 900}, latest: baseLatest},
		{name: "desktop shell", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 910}, latest: baseLatest},
		{name: "shell role", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 303}, latest: baseLatest},
		{name: "minimized", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300}, latest: baseLatest},
		{name: "missing pid", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 301}, latest: baseLatest},
		{name: "missing bounds", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 302}, latest: baseLatest},
		{name: "zero bounds", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 305}, latest: baseLatest},
		{name: "has taskbar flag", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 306}, latest: baseLatest},
		{name: "offscreen", selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 304}, latest: baseLatest},
		{
			name:     "window cross selection",
			selector: ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 300},
			latest:   func() Observation { return observeSelWindowObs(0, 200) },
		},
		{
			name:     "window stale snapshot",
			selector: ObserveWindowRequest{SnapshotID: "snap_old", WindowID: 200},
			latest:   func() Observation { return observeSelWindowObs(0, 200) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				o.FramePush = FramePushPolicy{Mode: FramePushOff}
				a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
					return tc.latest(), nil
				}
				p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
					switch call {
					case 0:
						sel := tc.selector
						return ProviderTurn{ObserveWindow: &sel}, nil
					case 1:
						found := false
						for _, item := range req.Context {
							if item.Kind == ContextToolError && item.ToolError != nil &&
								item.ToolError.Tool == "observe_window" && item.ToolError.Message != "" {
								found = true
							}
						}
						if !found {
							t.Errorf("invalid observe_window missing ToolError context: %+v", req.Context)
						}
						return ProviderTurn{FinalAnswer: "corrected"}, nil
					default:
						return ProviderTurn{}, errors.New("unexpected provider call")
					}
				}
			})
			if err := b.SubmitInput(context.Background(), "inspect browser"); err != nil {
				t.Fatalf("SubmitInput: %v", err)
			}
			res := waitResult(t, results, "completed", func(res TurnResult) bool {
				return res.Status == TurnStatusCompleted
			})
			if res.FinalAnswer != "corrected" || provider.callCount() != 2 {
				t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
			}
			calls := adapter.snapshotCalls()
			if len(calls.observes) != 1 || len(calls.actions) != 0 {
				t.Fatalf("observes=%d actions=%d, want 1/0", len(calls.observes), len(calls.actions))
			}
		})
	}
}

func TestInvalidObserveWindowCountsInMixedProgressGuard(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return observeSelDesktopObs(call), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "stale_snapshot", WindowID: 200}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "select window"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "mixed guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard {
		t.Fatalf("result error = %+v, want %s", res.Error, CodeLoopGuard)
	}
	if !strings.Contains(res.Error.Message, "no-progress") {
		t.Fatalf("loop guard message = %q", res.Error.Message)
	}
	if provider.callCount() != 6 || len(adapter.snapshotCalls().observes) != 1 || len(adapter.snapshotCalls().actions) != 0 {
		t.Fatalf("providerCalls=%d observes=%d actions=%d, want 6/1/0", provider.callCount(), len(adapter.snapshotCalls().observes), len(adapter.snapshotCalls().actions))
	}
	_, reqs := provider.snapshot()
	if !mixedHasCorrectiveFeedback(reqs[3]) {
		t.Fatalf("invalid observe_window at third no-progress decision missing corrective feedback")
	}
	foundInvalid := false
	for _, item := range reqs[3].Context {
		if item.Kind == ContextToolError && item.ToolError != nil && item.ToolError.Tool == "observe_window" {
			foundInvalid = true
		}
	}
	if !foundInvalid {
		t.Fatalf("invalid observe_window ToolError not fed back before guard stop")
	}
}

func TestObserveWindowResponseVerification(t *testing.T) {
	cases := []struct {
		name     string
		returned Observation
	}{
		{name: "wrong window id", returned: observeSelWindowObs(1, 999)},
		{
			name: "wrong scope",
			returned: Observation{
				SnapshotID: "snap_2", ObservationRevision: 2, GeometryRevision: 1,
				Scope: "desktop", WindowID: 200, Text: "wrong scope",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
				o.FramePush = FramePushPolicy{Mode: FramePushOff}
				a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
					if call == 0 {
						return observeSelDesktopObs(call), nil
					}
					return tc.returned, nil
				}
				p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
					if call != 0 {
						t.Errorf("provider called after mismatched window observation: call=%d", call)
						return ProviderTurn{}, errors.New("unexpected provider call")
					}
					return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
				}
			})
			if err := b.SubmitInput(context.Background(), "inspect browser"); err != nil {
				t.Fatalf("SubmitInput: %v", err)
			}
			res := waitResult(t, results, "failed", func(res TurnResult) bool {
				return res.Status == TurnStatusFailed
			})
			if res.Error == nil || res.Error.Code != CodeObservationFailed ||
				!strings.Contains(res.Error.Message, "window observation mismatch") {
				t.Fatalf("result error = %+v, want %s window mismatch", res.Error, CodeObservationFailed)
			}
			if provider.callCount() != 1 || len(adapter.snapshotCalls().observes) != 2 || len(adapter.snapshotCalls().actions) != 0 {
				t.Fatalf("providerCalls=%d observes=%d actions=%d, want 1/2/0", provider.callCount(), len(adapter.snapshotCalls().observes), len(adapter.snapshotCalls().actions))
			}
		})
	}
}

func latestObservationSnapshotID(req ProviderRequest) string {
	var snapshotID string
	for _, item := range req.Context {
		if item.Kind == ContextObservation && item.Observation != nil {
			snapshotID = item.Observation.SnapshotID
		}
	}
	return snapshotID
}

func TestObserveWindowRefreshesSameWindow(t *testing.T) {
	t.Run("refresh after desktop selection", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
				if call == 0 {
					return observeSelDesktopObs(call), nil
				}
				return observeSelWindowObs(call, 200), nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
				case 1:
					snapshotID := latestObservationSnapshotID(req)
					if snapshotID != "snap_2" {
						t.Errorf("latest window snapshot = %q, want snap_2", snapshotID)
					}
					return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: snapshotID, WindowID: 200}}, nil
				case 2:
					if latestObservationSnapshotID(req) != "snap_3" {
						t.Errorf("refresh did not update latest observation: %+v", req.Context)
					}
					return ProviderTurn{FinalAnswer: "same window refreshed"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "inspect browser"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "same window refreshed" || provider.callCount() != 3 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		calls := adapter.snapshotCalls()
		if len(calls.observes) != 3 || len(calls.actions) != 0 {
			t.Fatalf("observes=%d actions=%d, want 3/0", len(calls.observes), len(calls.actions))
		}
		for i, req := range calls.observes[1:] {
			if req.Scope != "window" || req.WindowID != 200 {
				t.Errorf("window observe request %d = %+v", i+1, req)
			}
		}
	})

	t.Run("pinned window observation can refresh itself", func(t *testing.T) {
		b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
			o.FramePush = FramePushPolicy{Mode: FramePushOff}
			a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
				return observeSelWindowObs(call, 200), nil
			}
			p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
				switch call {
				case 0:
					return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
				case 1:
					if latestObservationSnapshotID(req) != "snap_2" {
						t.Errorf("pinned refresh missed fresh observation: %+v", req.Context)
					}
					return ProviderTurn{FinalAnswer: "pinned refreshed"}, nil
				default:
					return ProviderTurn{}, errors.New("unexpected provider call")
				}
			}
		})
		if err := b.SubmitInput(context.Background(), "refresh pinned window"); err != nil {
			t.Fatalf("SubmitInput: %v", err)
		}
		res := waitResult(t, results, "completed", func(res TurnResult) bool {
			return res.Status == TurnStatusCompleted
		})
		if res.FinalAnswer != "pinned refreshed" || provider.callCount() != 2 {
			t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
		}
		calls := adapter.snapshotCalls()
		if len(calls.observes) != 2 || calls.observes[0].Scope != "" ||
			calls.observes[1].Scope != "window" || calls.observes[1].WindowID != 200 {
			t.Fatalf("observes = %+v", calls.observes)
		}
	})
}

func TestRedundantObserveWindowRefreshCountsInMixedGuard(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return observeSelDesktopObs(call), nil
			}
			return observeSelWindowObs(call, 200), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
			}
			if call > 6 {
				t.Errorf("unexpected provider call %d after redundant refresh guard", call)
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
			return ProviderTurn{ObserveWindow: &ObserveWindowRequest{
				SnapshotID: latestObservationSnapshotID(req), WindowID: 200,
			}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "refresh browser"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "mixed guard failure", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if res.Error == nil || res.Error.Code != CodeLoopGuard ||
		!strings.Contains(res.Error.Message, "no-progress") {
		t.Fatalf("result error = %+v, want %s no-progress", res.Error, CodeLoopGuard)
	}
	if provider.callCount() != 7 || len(adapter.snapshotCalls().actions) != 0 {
		t.Fatalf("providerCalls=%d actions=%d, want 7/0", provider.callCount(), len(adapter.snapshotCalls().actions))
	}
	observes := adapter.snapshotCalls().observes
	if len(observes) != 8 {
		t.Fatalf("observes = %d, want 8", len(observes))
	}
	for i, req := range observes[1:] {
		if req.Scope != "window" || req.WindowID != 200 {
			t.Errorf("window observe request %d = %+v", i+1, req)
		}
	}
	_, reqs := provider.snapshot()
	if len(reqs) != 7 {
		t.Fatalf("provider requests = %d, want 7", len(reqs))
	}
	if mixedHasCorrectiveFeedback(reqs[3]) {
		t.Fatalf("corrective feedback appeared before third no-progress refresh decision")
	}
	if !mixedHasCorrectiveFeedback(reqs[4]) {
		t.Fatalf("provider request after third unchanged refresh missing corrective feedback")
	}
}

func TestObserveWindowRefreshWithoutChangeDoesNotResetNoProgress(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return observeSelDesktopObs(call), nil
			}
			return observeSelWindowObs(call, 200), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
			case 1, 2:
				return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
			case 3:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{
					SnapshotID: latestObservationSnapshotID(req), WindowID: 200,
				}}, nil
			default:
				if !mixedHasCorrectiveFeedback(req) {
					t.Errorf("final request after unchanged refresh missing corrective feedback")
				}
				return ProviderTurn{FinalAnswer: "stopped refreshing"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "refresh browser"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "stopped refreshing" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObserveWindowRefreshWithRealChangeResetsNoProgress(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			switch call {
			case 0:
				return observeSelDesktopObs(call), nil
			case 1:
				obs := observeSelWindowObs(call, 200)
				obs.Text = "old window text"
				return obs, nil
			default:
				obs := observeSelWindowObs(call, 200)
				obs.Text = "changed window text"
				obs.Elements[0].Name = "Changed address"
				return obs, nil
			}
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
			case 1, 2:
				return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
			case 3:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{
					SnapshotID: latestObservationSnapshotID(req), WindowID: 200,
				}}, nil
			case 4:
				if mixedHasCorrectiveFeedback(req) {
					t.Errorf("real observation change did not reset no-progress feedback state")
				}
				return ProviderTurn{ToolError: &ToolError{Tool: "click", Message: "bad"}}, nil
			default:
				if mixedHasCorrectiveFeedback(req) {
					t.Errorf("no-progress counter was not reset by real observation change")
				}
				return ProviderTurn{FinalAnswer: "changed window recovered"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "refresh browser"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "changed window recovered" || provider.callCount() != 6 {
		t.Fatalf("final=%q providerCalls=%d", res.FinalAnswer, provider.callCount())
	}
	if got := len(adapter.snapshotCalls().actions); got != 0 {
		t.Fatalf("submitted actions = %d, want 0", got)
	}
}

func TestObserveWindowSelectionDoesNotLeakAcrossTurns(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 1 {
				return observeSelWindowObs(call, 200), nil
			}
			return observeSelDesktopObs(call), nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{ObserveWindow: &ObserveWindowRequest{SnapshotID: "snap_1", WindowID: 200}}, nil
			case 1:
				return ProviderTurn{FinalAnswer: "first turn done"}, nil
			case 2:
				return ProviderTurn{FinalAnswer: "second turn done"}, nil
			default:
				return ProviderTurn{}, errors.New("unexpected provider call")
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "open browser docs"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	first := waitResult(t, results, "first completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if first.FinalAnswer != "first turn done" {
		t.Fatalf("first final = %q", first.FinalAnswer)
	}
	if err := b.SubmitInput(context.Background(), "new task"); err != nil {
		t.Fatalf("SubmitInput second: %v", err)
	}
	second := waitResult(t, results, "second completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if second.FinalAnswer != "second turn done" || provider.callCount() != 3 {
		t.Fatalf("second final=%q providerCalls=%d", second.FinalAnswer, provider.callCount())
	}
	observes := adapter.snapshotCalls().observes
	if len(observes) != 3 {
		t.Fatalf("observes = %d, want 3: %+v", len(observes), observes)
	}
	if observes[1].Scope != "window" || observes[1].WindowID != 200 {
		t.Fatalf("first turn selected window observation = %+v", observes[1])
	}
	if observes[2].Scope != "" || observes[2].WindowID != 0 {
		t.Fatalf("second turn leaked selected window: %+v", observes[2])
	}
}
