package agentbackend

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func observationHistoryItems(req ProviderRequest) []ContextItem {
	var out []ContextItem
	for _, item := range req.Context {
		if item.Kind == ContextObservationHistory {
			out = append(out, item)
		}
	}
	return out
}

func currentObservationItems(req ProviderRequest) []ContextItem {
	var out []ContextItem
	for _, item := range req.Context {
		if item.Kind == ContextObservation {
			out = append(out, item)
		}
	}
	return out
}

func TestObservationHistoryRetainsMultiStepScreenshotsAndOrder(t *testing.T) {
	longText := strings.Repeat("界", observationHistoryTextRunes+120)
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          fmt.Sprintf("snap_%d", call+1),
				ObservationRevision: int64(call + 1),
				GeometryRevision:    1,
				ObservedAt:          time.Now().UTC().Add(time.Duration(call) * time.Second),
				Scope:               "desktop",
				Text:                longText,
				Elements:            []ObservationElement{{Index: 0, Name: "SECRET_ELEMENT"}},
				Desktop: &ObservationDesktop{
					VirtualScreen:    ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
					ForegroundWindow: &ObservationWindow{WindowID: int64(100 + call + 1), PID: 42, ProcessName: "notepad", WindowTitle: "Doc", Foreground: true},
				},
			}, nil
		}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			id := uint64(call + 1)
			return []ImageRef{{
				FrameID: id, PTSus: int64(id) * 1000, GeometryRevision: 1,
				SourceWidth: 100, SourceHeight: 50, ImageWidth: 50, ImageHeight: 25, ScalePercent: 50,
				Format: "jpeg", Data: []byte(fmt.Sprintf("frame-%d", id)),
			}}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			histories := observationHistoryItems(req)
			currents := currentObservationItems(req)
			if len(currents) != 1 {
				t.Fatalf("call %d current observations = %d, want 1: %+v", call, len(currents), req.Context)
			}
			if got := currents[0].Observation.SnapshotID; got != fmt.Sprintf("snap_%d", call+1) {
				t.Fatalf("call %d current observation = %q, want snap_%d", call, got, call+1)
			}
			switch call {
			case 0:
				if len(histories) != 0 {
					t.Fatalf("call 0 unexpected history: %+v", histories)
				}
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}}}, nil
			case 1:
				if len(histories) != 1 || histories[0].Observation == nil || histories[0].Observation.SnapshotID != "snap_1" {
					t.Fatalf("call 1 history = %+v, want snap_1", histories)
				}
				checkObservationHistoryCopy(t, histories[0], "snap_1", 1)
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}}}, nil
			case 2:
				if len(histories) != 2 {
					t.Fatalf("call 2 history len = %d, want 2: %+v", len(histories), histories)
				}
				if histories[0].Observation.SnapshotID != "snap_1" || histories[1].Observation.SnapshotID != "snap_2" {
					t.Fatalf("call 2 history order = %q, %q", histories[0].Observation.SnapshotID, histories[1].Observation.SnapshotID)
				}
				checkObservationHistoryCopy(t, histories[0], "snap_1", 1)
				checkObservationHistoryCopy(t, histories[1], "snap_2", 2)
				var kinds []ContextItemKind
				for _, item := range req.Context {
					kinds = append(kinds, item.Kind)
				}
				want := []ContextItemKind{
					ContextAction, ContextActionResult, ContextObservationHistory,
					ContextAction, ContextActionResult, ContextObservationHistory,
					ContextObservation, ContextImages,
				}
				if len(kinds) != len(want) {
					t.Fatalf("context kinds = %v, want %v", kinds, want)
				}
				for i := range want {
					if kinds[i] != want[i] {
						t.Fatalf("context kind[%d] = %q, want %q (all=%v)", i, kinds[i], want[i], kinds)
					}
				}
				return ProviderTurn{FinalAnswer: "history seen"}, nil
			default:
				return ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "keep history"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "history seen" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func checkObservationHistoryCopy(t *testing.T, item ContextItem, snapshotID string, frameID uint64) {
	t.Helper()
	if item.Observation == nil {
		t.Fatalf("history item missing observation")
	}
	obs := item.Observation
	if obs.SnapshotID != snapshotID {
		t.Fatalf("history snapshot = %q, want %q", obs.SnapshotID, snapshotID)
	}
	if obs.Image != nil {
		t.Fatalf("history observation must not retain Image")
	}
	if len(obs.Elements) != 0 {
		t.Fatalf("history observation retained elements: %+v", obs.Elements)
	}
	if got := len([]rune(obs.Text)); got != observationHistoryTextRunes {
		t.Fatalf("history text runes = %d, want %d", got, observationHistoryTextRunes)
	}
	if obs.Desktop == nil || obs.Desktop.ForegroundWindow == nil || obs.Desktop.ForegroundWindow.ProcessName != "notepad" {
		t.Fatalf("history observation lost desktop foreground metadata: %+v", obs.Desktop)
	}
	if obs.CaptureEpoch == 0 {
		t.Fatalf("history observation lost freshness metadata")
	}
	if len(item.Images) != 1 || item.Images[0].FrameID != frameID || len(item.Images[0].Data) == 0 {
		t.Fatalf("history images = %+v, want frame %d", item.Images, frameID)
	}
}

func TestObservationHistoryTrimsByCount(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.MaxObservationHistory = 2
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          fmt.Sprintf("snap_%d", call+1),
				ObservationRevision: int64(call + 1),
				GeometryRevision:    1,
				ObservedAt:          time.Now().UTC().Add(time.Duration(call) * time.Second),
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call < 3 {
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}}}, nil
			}
			histories := observationHistoryItems(req)
			if len(histories) != 2 {
				t.Fatalf("history len = %d, want 2: %+v", len(histories), histories)
			}
			if histories[0].Observation.SnapshotID != "snap_2" || histories[1].Observation.SnapshotID != "snap_3" {
				t.Fatalf("history snapshots = %q, %q, want snap_2, snap_3", histories[0].Observation.SnapshotID, histories[1].Observation.SnapshotID)
			}
			return ProviderTurn{FinalAnswer: "trimmed"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "trim history"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "trimmed" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationHistoryTrimsByByteBudget(t *testing.T) {
	makeItem := func(snapshot string, size int) ContextItem {
		return ContextItem{
			Kind:        ContextObservationHistory,
			Observation: &Observation{SnapshotID: snapshot},
			Images:      []ImageRef{{FrameID: 1, Format: "jpeg", Data: make([]byte, size)}},
		}
	}
	items := []ContextItem{
		{Kind: ContextAction, Action: &Action{Type: ActionWait}},
		makeItem("snap_old", 60),
		makeItem("snap_mid", 60),
		makeItem("snap_new", 60),
	}
	got := trimObservationHistory(items, 10, 120)
	histories := observationHistoryItems(ProviderRequest{Context: got})
	if len(histories) != 2 || histories[0].Observation.SnapshotID != "snap_mid" || histories[1].Observation.SnapshotID != "snap_new" {
		t.Fatalf("trimmed history = %+v, want snap_mid, snap_new", histories)
	}
	if got[0].Kind != ContextAction {
		t.Fatalf("trim removed non-history item: %+v", got)
	}
}

func TestObservationHistorySealDeduplicatesAndSkipsStale(t *testing.T) {
	b := &Backend{opts: Options{MaxContextItems: 512, MaxObservationHistory: 10}}
	items := b.sealObservationHistory(nil, nil, nil)
	if len(items) != 0 {
		t.Fatalf("nil previous observation was sealed: %+v", items)
	}
	stale := &Observation{SnapshotID: "snap_stale", Stale: true}
	items = b.sealObservationHistory(nil, stale, nil)
	if len(items) != 0 {
		t.Fatalf("stale previous observation was sealed: %+v", items)
	}
	prev := &Observation{SnapshotID: "snap_1", ObservationRevision: 1}
	items = b.sealObservationHistory(nil, prev, nil)
	items = b.sealObservationHistory(items, prev, nil)
	if histories := observationHistoryItems(ProviderRequest{Context: items}); len(histories) != 1 {
		t.Fatalf("duplicate snapshotId history = %+v, want 1", histories)
	}
}

func TestObservationHistoryNotSealedWhenReplacedObservationIsStale(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.FramePush = FramePushPolicy{Mode: FramePushOff}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return Observation{
					SnapshotID: "snap_1", ObservationRevision: 1, GeometryRevision: 1,
					ObservedAt: time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC),
				}, nil
			}
			return Observation{
				SnapshotID: "snap_2", ObservationRevision: 2, GeometryRevision: 1,
				ObservedAt: time.Date(2026, 12, 24, 1, 0, 2, 0, time.UTC),
			}, nil
		}
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			return ActionResult{
				ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered,
				Observation: &Observation{
					SnapshotID: "snap_stale", ObservationRevision: 0, GeometryRevision: 1,
					ObservedAt: time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC),
				},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Action: &Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}}}, nil
			case 1:
				for _, item := range observationHistoryItems(req) {
					if item.Observation != nil && item.Observation.SnapshotID == "snap_stale" {
						t.Fatalf("stale observation was sealed into history: %+v", item.Observation)
					}
				}
				if got := latestObservationHistorySnapshot(req); got == "snap_stale" {
					t.Fatalf("stale observation remained current history snapshot")
				}
				currents := currentObservationItems(req)
				if len(currents) != 1 || currents[0].Observation.SnapshotID != "snap_2" {
					t.Fatalf("current observations = %+v, want snap_2", currents)
				}
				return ProviderTurn{FinalAnswer: "stale skipped"}, nil
			default:
				return ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "click then stale"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "stale skipped" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationSummaryAppliedToCurrentAndHistory(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          "snap_1",
				ObservationRevision: 1,
				GeometryRevision:    1,
				ObservedAt:          time.Now().UTC(),
				Scope:               "desktop",
				Desktop: &ObservationDesktop{
					VirtualScreen:    ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
					ForegroundWindow: &ObservationWindow{WindowID: 7, PID: 42, ProcessName: "explorer", WindowTitle: "Applications", Foreground: true},
				},
			}, nil
		}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) {
			return nil, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{
					Action:        &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}},
					ScreenSummary: "Explorer Applications window listing app icons; Everything is visible.",
				}, nil
			case 1:
				histories := observationHistoryItems(req)
				if len(histories) != 1 || histories[0].Observation == nil {
					t.Fatalf("history = %+v, want one sealed observation", histories)
				}
				want := "Explorer Applications window listing app icons; Everything is visible."
				if got := histories[0].Observation.Summary; got != want {
					t.Fatalf("history summary = %q, want %q", got, want)
				}
				currents := currentObservationItems(req)
				if len(currents) != 1 || currents[0].Observation == nil || currents[0].Observation.Summary != "" {
					t.Fatalf("new current observation must not inherit previous summary: %+v", currents)
				}
				return ProviderTurn{FinalAnswer: "summary recorded"}, nil
			default:
				return ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "remember what you saw"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "summary recorded" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationSummaryFallbackFromForegroundWindow(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID: "snap_1", ObservationRevision: 1, GeometryRevision: 1, ObservedAt: time.Now().UTC(), Scope: "desktop",
				Desktop: &ObservationDesktop{
					VirtualScreen:    ObservationRect{X: 0, Y: 0, Width: 1920, Height: 1080},
					ForegroundWindow: &ObservationWindow{WindowID: 7, PID: 42, ProcessName: "explorer", WindowTitle: "Applications", Foreground: true},
				},
			}, nil
		}
		a.imagesFn = func(ctx context.Context, req ImageRequest, call int) ([]ImageRef, error) { return nil, nil }
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}}}, nil
			case 1:
				histories := observationHistoryItems(req)
				if len(histories) != 1 || histories[0].Observation == nil {
					t.Fatalf("history = %+v, want one sealed observation", histories)
				}
				if got := histories[0].Observation.Summary; got != "Foreground window: Applications (explorer)." {
					t.Fatalf("fallback summary = %q", got)
				}
				return ProviderTurn{FinalAnswer: "fallback checked"}, nil
			default:
				return ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "check fallback summary"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool { return res.Status == TurnStatusCompleted })
}

func latestObservationHistorySnapshot(req ProviderRequest) string {
	var snapshot string
	for _, item := range observationHistoryItems(req) {
		if item.Observation != nil {
			snapshot = item.Observation.SnapshotID
		}
	}
	return snapshot
}
