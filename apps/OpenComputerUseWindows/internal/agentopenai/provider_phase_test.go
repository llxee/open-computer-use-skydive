package agentopenai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func newSSEPhaseServer(t *testing.T, events []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, event := range events {
			_, _ = w.Write([]byte("data: " + event + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func collectPhases() (func(agentbackend.PhaseEvent), func() []agentbackend.PhaseEvent) {
	var mu sync.Mutex
	var phases []agentbackend.PhaseEvent
	observe := func(ev agentbackend.PhaseEvent) {
		mu.Lock()
		phases = append(phases, ev)
		mu.Unlock()
	}
	snapshot := func() []agentbackend.PhaseEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]agentbackend.PhaseEvent(nil), phases...)
	}
	return observe, snapshot
}

func TestStreamingPhaseReasoningContentAndToolCall(t *testing.T) {
	chunks := []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"reasoning_content": "checking sk-test-secret-123 then click\nnext line " + strings.Repeat("思", 200)},
		}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"content": "preparing action"},
		}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{
					"name":      "perform_action",
					"arguments": `{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"method":"auto","button":"left","clickCount":1}}`,
				},
			}}},
		}}}),
	}
	server := newSSEPhaseServer(t, chunks)
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "phase"})
	if err != nil {
		t.Fatal(err)
	}
	observe, snapshot := collectPhases()
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "click target",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
		OnPhase:    observe,
		Context: []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{
			SnapshotID: "snap_1", Scope: "window", WindowID: 42,
			Elements: []agentbackend.ObservationElement{{Index: 2}},
		}}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.Action == nil || turn.Action.Type != agentbackend.ActionClick {
		t.Fatalf("unexpected turn action: %+v", turn)
	}
	phases := snapshot()
	if len(phases) < 3 {
		t.Fatalf("expected waiting_ft/thinking/designing_action phases, got %+v", phases)
	}
	if phases[0].Phase != agentbackend.PhaseWaitingFT {
		t.Fatalf("first phase = %q", phases[0].Phase)
	}
	sawThinking := false
	sawDesigning := false
	for _, ev := range phases {
		if ev.Phase == agentbackend.PhaseThinking && ev.ThinkingSummary != "" {
			sawThinking = true
			if strings.Contains(ev.ThinkingSummary, "sk-test-secret-123") {
				t.Fatalf("phase summary leaked credential: %q", ev.ThinkingSummary)
			}
			if utf8.RuneCountInString(ev.ThinkingSummary) > agentbackend.DefaultThinkingSummaryMaxRunes {
				t.Fatalf("phase summary too long: %d", utf8.RuneCountInString(ev.ThinkingSummary))
			}
			if strings.ContainsAny(ev.ThinkingSummary, "\n\r\t") {
				t.Fatalf("phase summary contains control whitespace: %q", ev.ThinkingSummary)
			}
		}
		if ev.Phase == agentbackend.PhaseDesigningAction {
			sawDesigning = true
			if ev.ThinkingSummary != "" {
				t.Fatalf("designing_action must not carry summary: %+v", ev)
			}
		}
	}
	if !sawThinking || !sawDesigning {
		t.Fatalf("missing phases: thinking=%v designing=%v phases=%+v", sawThinking, sawDesigning, phases)
	}
	last := phases[len(phases)-1]
	if last.Phase != agentbackend.PhaseDesigningAction {
		t.Fatalf("last phase = %q, want designing_action", last.Phase)
	}
}

func TestStreamingPhaseContentFallbackAction(t *testing.T) {
	full := `{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"method":"auto","button":"left","clickCount":1}}`
	chunks := []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": full[:20]}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": full[20:]}}}}),
	}
	server := newSSEPhaseServer(t, chunks)
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	observe, snapshot := collectPhases()
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "click",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
		OnPhase:    observe,
		Context: []agentbackend.ContextItem{{Kind: agentbackend.ContextObservation, Observation: &agentbackend.Observation{
			SnapshotID: "snap_1", Scope: "window", WindowID: 42,
			Elements: []agentbackend.ObservationElement{{Index: 2}},
		}}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.Action == nil || turn.Action.Type != agentbackend.ActionClick {
		t.Fatalf("expected fallback action, got %+v", turn)
	}
	phases := snapshot()
	if len(phases) < 3 {
		t.Fatalf("expected waiting_ft/thinking/designing_action, got %+v", phases)
	}
	if phases[0].Phase != agentbackend.PhaseWaitingFT {
		t.Fatalf("first phase = %q", phases[0].Phase)
	}
	sawThinking := false
	for _, ev := range phases {
		if ev.Phase == agentbackend.PhaseThinking {
			sawThinking = true
			if ev.ThinkingSummary != "" {
				t.Fatalf("content-only thinking must not fabricate summary: %+v", ev)
			}
		}
	}
	if !sawThinking || phases[len(phases)-1].Phase != agentbackend.PhaseDesigningAction {
		t.Fatalf("fallback phases = %+v", phases)
	}
}

func TestStreamingPhaseReasoningEffortNoneAndContentOnly(t *testing.T) {
	// reasoning_effort:none must never expose thinking summary even if the
	// endpoint sends reasoning_content.
	finalJSON := `{"finalAnswer":"done"}`
	chunks := []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "hidden reasoning should not show"}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": finalJSON}}}}),
	}
	server := newSSEPhaseServer(t, chunks)
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, ReasoningEffort: "none"})
	if err != nil {
		t.Fatal(err)
	}
	observe, snapshot := collectPhases()
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "finish only",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
		OnPhase:    observe,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", turn.FinalAnswer)
	}
	phases := snapshot()
	if len(phases) < 2 || phases[0].Phase != agentbackend.PhaseWaitingFT {
		t.Fatalf("phases = %+v", phases)
	}
	sawThinking := false
	for _, ev := range phases {
		if ev.Phase == agentbackend.PhaseThinking {
			sawThinking = true
			if ev.ThinkingSummary != "" {
				t.Fatalf("reasoning_effort=none must not expose summary: %+v", ev)
			}
		}
		if ev.Phase == agentbackend.PhaseDesigningAction {
			t.Fatalf("content-only finish must not report designing_action: %+v", phases)
		}
	}
	if !sawThinking {
		t.Fatalf("missing thinking phase: %+v", phases)
	}

	// No reasoning support: content-only stream reports waiting_ft->thinking,
	// never designing_action and never invents a summary.
	server2 := newSSEPhaseServer(t, []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": `{"finalAnswer":`}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": `"ok"}`}}}}),
	})
	defer server2.Close()
	prov2, err := New(Config{Endpoint: server2.URL})
	if err != nil {
		t.Fatal(err)
	}
	observe2, snapshot2 := collectPhases()
	turn2, err := prov2.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "final only",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
		OnPhase:    observe2,
	})
	if err != nil {
		t.Fatalf("Generate2: %v", err)
	}
	if turn2.FinalAnswer != "ok" {
		t.Fatalf("final answer2 = %q", turn2.FinalAnswer)
	}
	phases2 := snapshot2()
	if len(phases2) < 2 || phases2[0].Phase != agentbackend.PhaseWaitingFT {
		t.Fatalf("phases2 = %+v", phases2)
	}
	for _, ev := range phases2 {
		if ev.Phase == agentbackend.PhaseDesigningAction {
			t.Fatalf("content-only final must not report designing_action: %+v", phases2)
		}
		if ev.ThinkingSummary != "" {
			t.Fatalf("no reasoning must not fabricate summary: %+v", ev)
		}
		if ev.Phase == agentbackend.PhaseThinking {
			return
		}
	}
	t.Fatalf("missing thinking phase: %+v", phases2)
}

func TestStreamingPhaseFirstDeltaToolCallSkipsThinking(t *testing.T) {
	chunks := []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": "call_1", "type": "function",
			"function": map[string]any{
				"name":      "finish",
				"arguments": `{"finalAnswer":"direct tool call"}`,
			},
		}}}}}}),
	}
	server := newSSEPhaseServer(t, chunks)
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	observe, snapshot := collectPhases()
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "finish",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
		OnPhase:    observe,
	})
	if err != nil || turn.FinalAnswer != "direct tool call" {
		t.Fatalf("Generate = %+v, err=%v", turn, err)
	}
	phases := snapshot()
	if len(phases) != 2 || phases[0].Phase != agentbackend.PhaseWaitingFT || phases[1].Phase != agentbackend.PhaseDesigningAction {
		t.Fatalf("expected waiting_ft -> designing_action, got %+v", phases)
	}
}
