package agentbackend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTurnMetricsRecordsProviderTimingAndActionLatency(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		a.submitFn = func(ctx context.Context, action Action, call int) (ActionResult, error) {
			time.Sleep(12 * time.Millisecond)
			return ActionResult{ActionID: action.ID, Status: ActionStatusDelivered, Delivery: DeliveryDelivered}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			switch call {
			case 0:
				time.Sleep(4 * time.Millisecond)
				return ProviderTurn{
					Action: &Action{Type: ActionClick, Params: map[string]any{"method": "auto"}},
					Usage:  &ProviderUsage{InputTokens: 10, OutputTokens: 3},
					Timing: &ProviderTiming{
						HeadersMs:      20,
						TTFTMs:         123.456,
						FirstContentMs: 150.789,
						TotalMs:        200,
						Streamed:       true,
					},
				}, nil
			default:
				return ProviderTurn{
					FinalAnswer: "done",
					Usage:       &ProviderUsage{InputTokens: 12, OutputTokens: 4},
					Timing: &ProviderTiming{
						HeadersMs:      18,
						TTFTMs:         50.1,
						FirstContentMs: 60.2,
						TotalMs:        90,
						Streamed:       true,
					},
				}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "click the safe button"); err != nil {
		t.Fatalf("SubmitInput: %v", err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted && res.FinalAnswer == "done"
	})
	m := res.Metrics
	if m == nil {
		t.Fatal("turn metrics missing")
	}
	if m.TurnDurationMs <= 0 {
		t.Fatalf("turnDurationMs = %v", m.TurnDurationMs)
	}
	if m.Observations != 2 || m.ObservationTotalMs < 0 || m.ObservationMaxMs < 0 || m.ImageRequests != 2 || m.ImageTotalMs < 0 || m.ImageMaxMs < 0 {
		t.Fatalf("observation/image metrics = %+v", m)
	}
	if len(m.ProviderSteps) != 2 {
		t.Fatalf("provider steps = %+v", m.ProviderSteps)
	}
	first := m.ProviderSteps[0]
	if first.Step != 1 || first.Kind != "action" || !first.Streamed || first.TTFTMs != 123.456 || first.FirstContentMs != 150.789 {
		t.Fatalf("first provider metrics = %+v", first)
	}
	if first.TotalMs <= 0 || first.InputTokens != 10 || first.OutputTokens != 3 {
		t.Fatalf("first provider total/tokens = %+v", first)
	}
	second := m.ProviderSteps[1]
	if second.Step != 2 || second.Kind != "finish" || second.TTFTMs != 50.1 || second.OutputTokens != 4 {
		t.Fatalf("second provider metrics = %+v", second)
	}
	if len(m.Actions) != 1 {
		t.Fatalf("actions = %+v", m.Actions)
	}
	action := m.Actions[0]
	if action.Step != 1 || action.Type != "click" || action.Status != "delivered" || action.Delivery != "delivered" {
		t.Fatalf("action metadata = %+v", action)
	}
	if action.SubmitMs <= 0 || action.TotalMs <= 0 || action.TotalMs < action.SubmitMs {
		t.Fatalf("action latency = %+v", action)
	}
	if m.ActionTotalMs <= 0 || action.ConsentWaitMs != 0 {
		t.Fatalf("aggregate action latency = %+v", m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal metrics: %v", err)
	}
	text := string(raw)
	for _, forbidden := range []string{"click the safe button", "fake page content", "done"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("metrics leaked sensitive content %q: %s", forbidden, text)
		}
	}
}
