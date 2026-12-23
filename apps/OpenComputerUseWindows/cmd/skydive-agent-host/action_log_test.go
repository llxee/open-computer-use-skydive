package main

import (
	"context"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestOnActionEmitsLiveStartedAndFinishedEvents(t *testing.T) {
	output := captureEmitOutput(t)
	b, _, _, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		o.OnAction = emitActionEvent
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			if call == 0 {
				return agentbackend.ProviderTurn{Action: &agentbackend.Action{
					Type:   agentbackend.ActionClick,
					Target: map[string]any{"kind": "element", "snapshotId": "snap_1", "elementIndex": 2},
					Params: map[string]any{"method": "auto", "button": "left", "clickCount": 1},
				}}, nil
			}
			return agentbackend.ProviderTurn{FinalAnswer: "ok"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "click it"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res agentbackend.TurnResult) bool {
		return res.Status == agentbackend.TurnStatusCompleted
	})
	if res.FinalAnswer != "ok" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	text := output()
	started := "EVENT action_started step=1 action_id=turn-1-step-1 type=click target_kind=element target=kind:element,snapshot:snap_1,elementIndex:2 params=method:auto,button:left,clickCount:1 batch=single"
	finished := "EVENT action_finished step=1 action_id=turn-1-step-1 type=click target_kind=element target=kind:element,snapshot:snap_1,elementIndex:2 params=method:auto,button:left,clickCount:1 batch=single status=delivered delivery=delivered"
	startIdx := strings.Index(text, started)
	finishIdx := strings.Index(text, finished)
	if startIdx < 0 {
		t.Fatalf("output missing action_started line:\n%s", text)
	}
	if finishIdx < 0 {
		t.Fatalf("output missing action_finished line:\n%s", text)
	}
	if startIdx > finishIdx {
		t.Fatalf("action_started appeared after action_finished:\n%s", text)
	}
}

func TestFormatActionEventLine(t *testing.T) {
	started := formatActionEventLine(agentbackend.ActionEvent{
		Phase: "started",
		ActionMetrics: agentbackend.ActionMetrics{
			Step:          2,
			ActionID:      "turn-1-step-2",
			Type:          "click",
			TargetKind:    "desktopElement",
			TargetSummary: "kind:desktopElement,snapshot:snap_3,elementIndex:1",
			ParamsSummary: "method:auto,button:left,clickCount:1",
		},
	})
	for _, want := range []string{
		"action_started step=2",
		"action_id=turn-1-step-2",
		"type=click",
		"target_kind=desktopElement",
		"target=kind:desktopElement,snapshot:snap_3,elementIndex:1",
		"params=method:auto,button:left,clickCount:1",
		"batch=single",
	} {
		if !strings.Contains(started, want) {
			t.Fatalf("started line %q missing %q", started, want)
		}
	}
	if strings.Contains(started, "status=") || strings.Contains(started, "total_ms=") {
		t.Fatalf("started line should not include result fields: %q", started)
	}

	finished := formatActionEventLine(agentbackend.ActionEvent{
		Phase: "finished",
		ActionMetrics: agentbackend.ActionMetrics{
			Step:          2,
			ActionID:      "turn-1-step-2",
			Type:          "click",
			TargetKind:    "desktopElement",
			TargetSummary: "kind:desktopElement,snapshot:snap_3,elementIndex:1",
			ParamsSummary: "method:auto,button:left,clickCount:1",
			BatchIndex:    2,
			BatchSize:     3,
			Status:        "failed",
			Delivery:      "not_started",
			ErrorCode:     "action/stale_target",
			ErrorMessage:  "Desktop element identity or geometry changed",
			SubmitMs:      12.5,
			TotalMs:       13,
		},
	})
	for _, want := range []string{
		"action_finished step=2",
		"batch=2/3",
		"status=failed",
		"delivery=not_started",
		"error_code=action/stale_target",
		"error_message=Desktop element identity or geometry changed",
		"submit_ms=12.500",
		"total_ms=13.000",
	} {
		if !strings.Contains(finished, want) {
			t.Fatalf("finished line %q missing %q", finished, want)
		}
	}
}
