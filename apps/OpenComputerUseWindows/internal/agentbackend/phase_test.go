package agentbackend

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func waitStatus(t *testing.T, b *Backend, what string, pred func(StatusSnapshot) bool) StatusSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sta := b.Status()
		if pred(sta) {
			return sta
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; status=%+v", what, b.Status())
	return StatusSnapshot{}
}

func TestProviderPhaseLifecycleAndSummarySanitization(t *testing.T) {
	var backendRef *Backend
	var phases []ProviderPhase
	var eventsMu sync.Mutex
	var events []StatusEvent
	b, _, _, results := newTestBackend(t, func(o *Options, _ *fakeAdapter, p *fakeProvider) {
		o.EventOptions.DisableCoalescing = false
		o.EventOptions.Interval = 5 * time.Millisecond
		o.EventOptions.Callback = func(ev StatusEvent) {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			start := backendRef.Status()
			if start.LLM == nil || start.LLM.Phase != PhaseWaitingFT {
				t.Errorf("backend did not expose waiting_ft before provider call: %+v", start.LLM)
			}
			if req.OnPhase == nil {
				t.Fatal("ProviderRequest.OnPhase must be set")
			}
			secret := "sk-super-secret-phase-token"
			longReasoning := "checking " + secret + " password=hunter2 TOP_SECRET_INPUT " + strings.Repeat("思", 180)
			req.OnPhase(PhaseEvent{Phase: PhaseWaitingFT})
			time.Sleep(12 * time.Millisecond)
			req.OnPhase(PhaseEvent{Phase: PhaseThinking, ThinkingSummary: longReasoning})
			phases = append(phases, PhaseThinking)
			time.Sleep(12 * time.Millisecond)
			afterThinking := backendRef.Status()
			if afterThinking.LLM == nil || afterThinking.LLM.Phase != PhaseThinking {
				t.Fatalf("expected thinking phase, got %+v", afterThinking.LLM)
			}
			summary := afterThinking.LLM.ThinkingSummary
			if summary == "" {
				t.Fatal("expected sanitized non-empty thinking summary")
			}
			if utf8.RuneCountInString(summary) > DefaultThinkingSummaryMaxRunes {
				t.Fatalf("summary too long: %d runes", utf8.RuneCountInString(summary))
			}
			for _, leak := range []string{secret, "hunter2", "TOP_SECRET_INPUT", "\n", "\t"} {
				if strings.Contains(summary, leak) {
					t.Fatalf("summary leaked %q: %q", leak, summary)
				}
			}
			if !strings.Contains(summary, "[REDACTED]") {
				t.Fatalf("expected redaction marker in summary: %q", summary)
			}
			// A summary update in the same thinking phase is rate-limited.
			req.OnPhase(PhaseEvent{Phase: PhaseThinking, ThinkingSummary: "second summary"})
			if got := backendRef.Status().LLM.ThinkingSummary; got == "second summary" {
				t.Fatalf("summary update ignored rate limit: %q", got)
			}
			req.OnPhase(PhaseEvent{Phase: PhaseDesigningAction, ThinkingSummary: "must-not-carry"})
			phases = append(phases, PhaseDesigningAction)
			time.Sleep(12 * time.Millisecond)
			afterDesign := backendRef.Status()
			if afterDesign.LLM == nil || afterDesign.LLM.Phase != PhaseDesigningAction || afterDesign.LLM.ThinkingSummary != "" {
				t.Fatalf("expected designing_action without summary, got %+v", afterDesign.LLM)
			}
			if afterDesign.LLM.Seq <= afterThinking.LLM.Seq {
				t.Fatalf("LLM status sequence did not advance: %d -> %d", afterThinking.LLM.Seq, afterDesign.LLM.Seq)
			}
			return ProviderTurn{FinalAnswer: "phase answer"}, nil
		}
	})
	backendRef = b
	if err := b.SubmitInput(context.Background(), "TOP_SECRET_INPUT"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	final := b.Status()
	if final.State != StateDone || final.LLM != nil {
		t.Fatalf("terminal status must reset LLM phase: %+v", final)
	}
	if len(phases) != 2 {
		t.Fatalf("expected thinking+designing phases, got %v", phases)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		eventsMu.Lock()
		sawDone := false
		for _, ev := range events {
			if ev.Snapshot.State == StateDone {
				sawDone = true
				break
			}
		}
		eventsMu.Unlock()
		if sawDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for done status callback")
		}
		time.Sleep(5 * time.Millisecond)
	}
	eventsMu.Lock()
	copied := append([]StatusEvent(nil), events...)
	eventsMu.Unlock()
	sawLLMPhase := false
	sawThinking := false
	sawDesigning := false
	for _, ev := range copied {
		if ev.Kind == EventLLMPhase {
			sawLLMPhase = true
		}
		if ev.Snapshot.LLM != nil {
			if ev.Snapshot.LLM.Phase == PhaseThinking {
				sawThinking = true
			}
			if ev.Snapshot.LLM.Phase == PhaseDesigningAction {
				sawDesigning = true
			}
		}
	}
	if !sawLLMPhase || !sawThinking || !sawDesigning {
		t.Fatalf("events missing llm phase coverage: llmPhase=%v thinking=%v designing=%v events=%+v", sawLLMPhase, sawThinking, sawDesigning, copied)
	}
	raw, err := json.Marshal(copied)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"sk-super-secret-phase-token", "hunter2", "TOP_SECRET_INPUT", "second summary"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("status events leaked %q: %s", leak, raw)
		}
	}
}

func TestProviderPhaseDisableSummaryAndErrorCancelReset(t *testing.T) {
	// Summary disabled: thinking phase still reported, summary stays empty.
	var disabledRef *Backend
	b, _, _, results := newTestBackend(t, func(o *Options, _ *fakeAdapter, p *fakeProvider) {
		o.DisableThinkingSummary = true
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			req.OnPhase(PhaseEvent{Phase: PhaseThinking, ThinkingSummary: "should be dropped"})
			st := disabledRef.Status()
			if st.LLM == nil || st.LLM.Phase != PhaseThinking || st.LLM.ThinkingSummary != "" {
				t.Errorf("disabled summary must not surface: %+v", st.LLM)
			}
			return ProviderTurn{}, context.DeadlineExceeded
		}
	})
	disabledRef = b
	if err := b.SubmitInput(context.Background(), "fail turn"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "failed", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	waitStatus(t, b, "error state with reset LLM", func(s StatusSnapshot) bool {
		return s.State == StateError && s.LLM == nil
	})

	// Cancel: thinking phase is cleared and late provider phase events from the
	// cancelled turn are dropped.
	release := make(chan struct{})
	cancelB, _, _, cancelResults := newTestBackend(t, func(o *Options, _ *fakeAdapter, p *fakeProvider) {
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			req.OnPhase(PhaseEvent{Phase: PhaseThinking, ThinkingSummary: "still thinking"})
			close(release)
			<-ctx.Done()
			// Stale callback after cancellation must not resurrect a phase.
			req.OnPhase(PhaseEvent{Phase: PhaseDesigningAction, ThinkingSummary: "late"})
			return ProviderTurn{}, ctx.Err()
		}
	})
	if err := cancelB.SubmitInput(context.Background(), "cancel turn"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-release:
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not start")
	}
	if err := cancelB.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitResult(t, cancelResults, "cancelled", func(res TurnResult) bool {
		return res.Status == TurnStatusCancelled
	})
	waitStatus(t, cancelB, "paused state with reset LLM", func(s StatusSnapshot) bool {
		return s.State == StatePaused && s.LLM == nil
	})
	time.Sleep(30 * time.Millisecond)
	if st := cancelB.Status(); st.LLM != nil {
		t.Fatalf("stale phase event resurrected LLM status: %+v", st.LLM)
	}
}

func TestProviderPhaseCoalescingBounded(t *testing.T) {
	var mu sync.Mutex
	var llmCallbacks []time.Time
	b, _, _, results := newTestBackend(t, func(o *Options, _ *fakeAdapter, p *fakeProvider) {
		o.EventOptions.DisableCoalescing = false
		o.EventOptions.Interval = DefaultStatusEventInterval
		o.EventOptions.Callback = func(ev StatusEvent) {
			if ev.Kind == EventLLMPhase {
				mu.Lock()
				llmCallbacks = append(llmCallbacks, time.Now())
				mu.Unlock()
			}
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			for i := 0; i < 30; i++ {
				req.OnPhase(PhaseEvent{Phase: PhaseThinking, ThinkingSummary: "step summary detail"})
				time.Sleep(4 * time.Millisecond)
			}
			req.OnPhase(PhaseEvent{Phase: PhaseDesigningAction})
			select {
			case <-time.After(300 * time.Millisecond):
			case <-ctx.Done():
			}
			return ProviderTurn{FinalAnswer: "coalesced"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "coalesce phases"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	time.Sleep(350 * time.Millisecond)
	mu.Lock()
	times := append([]time.Time(nil), llmCallbacks...)
	mu.Unlock()
	if len(times) == 0 {
		t.Fatal("expected at least one coalesced llm phase callback")
	}
	// Provider emits 30 phase updates in ~120ms; coalescing must keep this
	// bounded near 5Hz rather than delivering each update.
	if len(times) > 4 {
		t.Fatalf("expected coalesced phase callbacks, got %d in %s", len(times), times[len(times)-1].Sub(times[0]))
	}
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < 150*time.Millisecond {
			t.Fatalf("phase callbacks violated low-frequency coalescing: gap=%s", gap)
		}
	}
}

func TestSanitizeThinkingSummaryBoundsAndNoFabrication(t *testing.T) {
	if got := SanitizeThinkingSummary("   \n\t  ", 120); got != "" {
		t.Fatalf("blank summary must be empty, got %q", got)
	}
	got := SanitizeThinkingSummary("line1\nline2\t token=abc123 "+strings.Repeat("x", 400), 80)
	if utf8.RuneCountInString(got) > 80 {
		t.Fatalf("summary not bounded: %d", utf8.RuneCountInString(got))
	}
	if strings.ContainsAny(got, "\n\r\t") || strings.Contains(got, "abc123") {
		t.Fatalf("summary not sanitized: %q", got)
	}
}
