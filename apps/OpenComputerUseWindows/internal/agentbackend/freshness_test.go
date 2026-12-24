package agentbackend

import (
	"context"
	"testing"
	"time"
)

func freshnessLatestObs(req ProviderRequest) *Observation {
	for i := len(req.Context) - 1; i >= 0; i-- {
		if req.Context[i].Kind == ContextObservation && req.Context[i].Observation != nil {
			return req.Context[i].Observation
		}
	}
	return nil
}

func freshnessLastImages(req ProviderRequest) []ImageRef {
	for i := len(req.Context) - 1; i >= 0; i-- {
		if req.Context[i].Kind == ContextImages && len(req.Context[i].Images) > 0 {
			return req.Context[i].Images
		}
	}
	return nil
}

func freshnessTestObs(snapshotID string, revision int64, second int64) Observation {
	return Observation{
		SnapshotID:          snapshotID,
		ObservationRevision: revision,
		GeometryRevision:    1,
		ObservedAt:          time.Unix(1700000000+second, 0).UTC(),
		Scope:               "desktop",
		Text:                "freshness fixture",
	}
}

func TestObservationFreshnessInitialObservationAndFrames(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			obs := freshnessLatestObs(req)
			if obs == nil {
				t.Errorf("provider call %d missing initial observation", call)
				return ProviderTurn{FinalAnswer: "missing"}, nil
			}
			if obs.Stale || obs.ObservedAfterAction || obs.AfterActionID != "" {
				t.Errorf("initial observation freshness = %+v, want fresh without action cause", obs)
			}
			if obs.CaptureEpoch != initialCaptureEpoch {
				t.Errorf("initial CaptureEpoch = %d, want %d", obs.CaptureEpoch, initialCaptureEpoch)
			}
			frames := freshnessLastImages(req)
			if len(frames) == 0 {
				t.Errorf("initial request missing temporary frame push")
				return ProviderTurn{FinalAnswer: "missing frames"}, nil
			}
			frame := frames[len(frames)-1]
			if frame.Stale || frame.ObservedAfterAction || frame.AfterActionID != "" {
				t.Errorf("initial frame freshness = %+v, want fresh without action cause", frame)
			}
			if frame.CaptureEpoch != obs.CaptureEpoch {
				t.Errorf("initial frame epoch = %d, want observation epoch %d", frame.CaptureEpoch, obs.CaptureEpoch)
			}
			return ProviderTurn{FinalAnswer: "initial ok"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "check initial freshness"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "initial freshness", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "initial ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationFreshnessActionResultObservationCause(t *testing.T) {
	resultObs := freshnessTestObs("snap_2", 2, 2)
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(_ context.Context, _ ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return freshnessTestObs("snap_1", 1, 1), nil
			}
			return resultObs, nil
		}
		a.submitFn = func(_ context.Context, action Action, _ int) (ActionResult, error) {
			obsCopy := resultObs
			return ActionResult{
				ActionID:    action.ID,
				Status:      ActionStatusDelivered,
				Delivery:    DeliveryDelivered,
				Observation: &obsCopy,
			}, nil
		}
		p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			obs := freshnessLatestObs(req)
			if obs == nil {
				t.Errorf("provider call %d missing observation", call)
				return ProviderTurn{FinalAnswer: "missing"}, nil
			}
			switch call {
			case 0:
				if obs.SnapshotID != "snap_1" || obs.ObservedAfterAction {
					t.Errorf("initial observation = %+v", obs)
				}
				return ProviderTurn{Action: &Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}}}, nil
			case 1:
				if obs.SnapshotID != "snap_2" || obs.Stale || !obs.ObservedAfterAction || obs.AfterActionID != "turn-1-step-1" {
					t.Errorf("post-action observation = %+v, want action cause turn-1-step-1", obs)
				}
				if obs.CaptureEpoch <= initialCaptureEpoch {
					t.Errorf("post-action CaptureEpoch = %d, want > %d", obs.CaptureEpoch, initialCaptureEpoch)
				}
				return ProviderTurn{FinalAnswer: "cause ok"}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{FinalAnswer: "unexpected"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "attribute action result observation"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "action cause", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "cause ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationFreshnessRejectsLateObservationAndKeepsCauseForWait(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(_ context.Context, _ ObserveRequest, call int) (Observation, error) {
			switch call {
			case 0:
				return freshnessTestObs("snap_2", 2, 2), nil
			case 1:
				return freshnessTestObs("snap_1", 1, 1), nil
			default:
				return freshnessTestObs("snap_3", 3, 3), nil
			}
		}
		p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			obs := freshnessLatestObs(req)
			if obs == nil {
				t.Errorf("provider call %d missing observation", call)
				return ProviderTurn{FinalAnswer: "missing"}, nil
			}
			switch call {
			case 0:
				if obs.SnapshotID != "snap_2" || obs.Stale {
					t.Errorf("initial observation = %+v", obs)
				}
				return ProviderTurn{Action: &Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_2", "elementIndex": 0}}}, nil
			case 1:
				if obs.SnapshotID != "snap_1" || !obs.Stale || obs.ObservedAfterAction || obs.AfterActionID != "" {
					t.Errorf("late observation = %+v, want stale without post-action cause", obs)
				}
				return ProviderTurn{Action: &Action{Type: ActionWait, Params: map[string]any{"durationMs": float64(100)}}}, nil
			case 2:
				if obs.SnapshotID != "snap_3" || obs.Stale || !obs.ObservedAfterAction || obs.AfterActionID != "turn-1-step-1" {
					t.Errorf("observation after wait = %+v, want cause turn-1-step-1", obs)
				}
				if obs.CaptureEpoch != initialCaptureEpoch+1 {
					t.Errorf("observation after wait CaptureEpoch = %d, want %d", obs.CaptureEpoch, initialCaptureEpoch+1)
				}
				return ProviderTurn{FinalAnswer: "wait ok"}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{FinalAnswer: "unexpected"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "reject late observation"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "late observation", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "wait ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationFreshnessFailedNotStartedThenChangedAction(t *testing.T) {
	b, adapter, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(_ context.Context, _ ObserveRequest, call int) (Observation, error) {
			switch call {
			case 0:
				return freshnessTestObs("snap_1", 1, 1), nil
			case 1:
				return freshnessTestObs("snap_2", 2, 2), nil
			default:
				return freshnessTestObs("snap_3", 3, 3), nil
			}
		}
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
			obs := freshnessLatestObs(req)
			if obs == nil {
				t.Errorf("provider call %d missing observation", call)
				return ProviderTurn{FinalAnswer: "missing"}, nil
			}
			switch call {
			case 0:
				if obs.Stale || obs.CaptureEpoch != initialCaptureEpoch {
					t.Errorf("initial observation = %+v", obs)
				}
				return ProviderTurn{Action: &Action{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}}}, nil
			case 1:
				if obs.SnapshotID != "snap_2" || obs.Stale || obs.ObservedAfterAction || obs.AfterActionID != "" {
					t.Errorf("observation after failed not_started = %+v, want fresh without action cause", obs)
				}
				if obs.CaptureEpoch != initialCaptureEpoch {
					t.Errorf("failed not_started advanced CaptureEpoch = %d, want %d", obs.CaptureEpoch, initialCaptureEpoch)
				}
				return ProviderTurn{Action: &Action{Type: ActionTypeText, Target: map[string]any{"kind": "element", "snapshotId": "snap_2", "elementIndex": 0}, Params: map[string]any{"text": "changed"}}}, nil
			case 2:
				if obs.SnapshotID != "snap_3" || obs.Stale || !obs.ObservedAfterAction || obs.AfterActionID != "turn-1-step-2" {
					t.Errorf("changed delivered action observation = %+v, want cause turn-1-step-2", obs)
				}
				if obs.CaptureEpoch != initialCaptureEpoch+1 {
					t.Errorf("changed action CaptureEpoch = %d, want %d", obs.CaptureEpoch, initialCaptureEpoch+1)
				}
				return ProviderTurn{FinalAnswer: "changed ok"}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{FinalAnswer: "unexpected"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "changed action path"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "changed action", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "changed ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if got := len(adapter.snapshotCalls().actions); got != 2 {
		t.Fatalf("submitted actions = %d, want 2", got)
	}
	if provider.callCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", provider.callCount())
	}
}

func TestObservationFreshnessBatchUsesLastWrittenActionCause(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.observeFn = func(_ context.Context, _ ObserveRequest, call int) (Observation, error) {
			if call == 0 {
				return freshnessTestObs("snap_1", 1, 1), nil
			}
			return freshnessTestObs("snap_2", 2, 2), nil
		}
		p.fn = func(_ context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			obs := freshnessLatestObs(req)
			if obs == nil {
				t.Errorf("provider call %d missing observation", call)
				return ProviderTurn{FinalAnswer: "missing"}, nil
			}
			switch call {
			case 0:
				return ProviderTurn{Actions: []Action{
					{Type: ActionClick, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}},
					{Type: ActionTypeText, Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 0}, Params: map[string]any{"text": "batch"}},
				}}, nil
			case 1:
				if obs.SnapshotID != "snap_2" || obs.Stale || !obs.ObservedAfterAction || obs.AfterActionID != "turn-1-step-1-2" {
					t.Errorf("batch observation = %+v, want cause turn-1-step-1-2", obs)
				}
				if obs.CaptureEpoch != initialCaptureEpoch+2 {
					t.Errorf("batch CaptureEpoch = %d, want %d", obs.CaptureEpoch, initialCaptureEpoch+2)
				}
				return ProviderTurn{FinalAnswer: "batch ok"}, nil
			default:
				t.Errorf("unexpected provider call %d", call)
				return ProviderTurn{FinalAnswer: "unexpected"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "batch freshness"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "batch freshness", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "batch ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
}

func TestObservationWatermarkActionObservationAndFrameStaleness(t *testing.T) {
	w := newObservationWatermark()
	initial := freshnessTestObs("snap_1", 1, 1)
	initialFrame := ImageRef{FrameID: 1, Format: "jpeg", Data: []byte("frame-1")}
	initial.Image = &initialFrame
	w.stampObservation(&initial)
	if initial.CaptureEpoch != initialCaptureEpoch || initial.Stale {
		t.Fatalf("initial watermark stamp = %+v", initial)
	}

	w.recordWriteAction("action-1")
	resultObs := freshnessTestObs("snap_2", 2, 2)
	w.stampObservation(&resultObs)
	if resultObs.Stale || !resultObs.ObservedAfterAction || resultObs.AfterActionID != "action-1" || resultObs.CaptureEpoch != initialCaptureEpoch+1 {
		t.Fatalf("action result observation stamp = %+v", resultObs)
	}

	late := freshnessTestObs("snap_1", 1, 1)
	w.stampObservation(&late)
	if !late.Stale || late.ObservedAfterAction || late.AfterActionID != "" {
		t.Fatalf("late observation stamp = %+v, want stale", late)
	}

	oldFrame := ImageRef{FrameID: 1, Format: "jpeg", Data: []byte("old")}
	w.stampImage(&oldFrame)
	if !oldFrame.Stale || oldFrame.ObservedAfterAction || oldFrame.AfterActionID != "" {
		t.Fatalf("old frame stamp = %+v, want stale", oldFrame)
	}
	newFrame := ImageRef{FrameID: 2, Format: "jpeg", Data: []byte("new")}
	w.stampImage(&newFrame)
	if newFrame.Stale || !newFrame.ObservedAfterAction || newFrame.AfterActionID != "action-1" || newFrame.CaptureEpoch != initialCaptureEpoch+1 {
		t.Fatalf("new frame stamp = %+v, want action-1", newFrame)
	}
}
