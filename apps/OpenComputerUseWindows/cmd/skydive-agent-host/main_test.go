package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

// waitTimeout bounds every blocking wait in these tests so a regression fails
// fast instead of hanging the package test run.
const waitTimeout = 5 * time.Second

type stubCancelCall struct {
	ActionID string
	Reason   string
}

// stubAdapter is a minimal agentbackend.RuntimeAdapter for host tests. It never
// touches the network or the desktop: observations are synthetic text,
// actions resolve as delivered and events come from an in-memory channel.
type stubAdapter struct {
	mu       sync.Mutex
	eventsCh chan agentbackend.RuntimeEvent
	observeN int
	actions  []agentbackend.Action
	cancels  []stubCancelCall
}

func newStubAdapter() *stubAdapter {
	return &stubAdapter{eventsCh: make(chan agentbackend.RuntimeEvent, 16)}
}

func (a *stubAdapter) Observe(ctx context.Context, req agentbackend.ObserveRequest) (agentbackend.Observation, error) {
	a.mu.Lock()
	a.observeN++
	n := a.observeN
	a.mu.Unlock()
	return agentbackend.Observation{
		SnapshotID:          fmt.Sprintf("snap_%d", n),
		ObservationRevision: int64(n),
		GeometryRevision:    1,
		ObservedAt:          time.Now().UTC(),
		Text:                "stub page content",
	}, nil
}

func (a *stubAdapter) RequestImages(ctx context.Context, req agentbackend.ImageRequest) ([]agentbackend.ImageRef, error) {
	return nil, nil
}

func (a *stubAdapter) SubmitAction(ctx context.Context, action agentbackend.Action) (agentbackend.ActionResult, error) {
	a.mu.Lock()
	a.actions = append(a.actions, action)
	a.mu.Unlock()
	return agentbackend.ActionResult{ActionID: action.ID, Status: agentbackend.ActionStatusDelivered, Delivery: agentbackend.DeliveryDelivered}, nil
}

func (a *stubAdapter) CancelAction(ctx context.Context, actionID string, reason string) error {
	a.mu.Lock()
	a.cancels = append(a.cancels, stubCancelCall{ActionID: actionID, Reason: reason})
	a.mu.Unlock()
	return nil
}

func (a *stubAdapter) SubscribeEvents(ctx context.Context) (<-chan agentbackend.RuntimeEvent, error) {
	return a.eventsCh, nil
}

func (a *stubAdapter) actionCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.actions)
}

// stubProvider is a minimal agentbackend.ModelProvider that records every
// request and can block on channels to create an in-flight turn.
type stubProvider struct {
	mu    sync.Mutex
	calls int
	reqs  []agentbackend.ProviderRequest
	fn    func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error)
}

func (p *stubProvider) Generate(ctx context.Context, req agentbackend.ProviderRequest) (agentbackend.ProviderTurn, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	reqCopy := req
	reqCopy.Context = append([]agentbackend.ContextItem(nil), req.Context...)
	p.reqs = append(p.reqs, reqCopy)
	fn := p.fn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, call)
	}
	return agentbackend.ProviderTurn{FinalAnswer: "stub answer"}, nil
}

func (p *stubProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// requestAt returns a recorded request. Callers must wait for the provider
// call's start signal first, since requests are recorded before fn runs.
func (p *stubProvider) requestAt(t *testing.T, index int) agentbackend.ProviderRequest {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if index >= len(p.reqs) {
		t.Fatalf("provider request %d not recorded (have %d)", index, len(p.reqs))
	}
	return p.reqs[index]
}

// newHostTestBackend builds a real agentbackend.Backend with stub dependencies.
// TurnPolicy is left unset unless a test configures it, so the backend default
// (interrupt) applies, matching the --turn-policy flag default.
func newHostTestBackend(t *testing.T, configure func(*agentbackend.Options, *stubAdapter, *stubProvider)) (*agentbackend.Backend, *stubAdapter, *stubProvider, <-chan agentbackend.TurnResult) {
	t.Helper()
	adapter := newStubAdapter()
	provider := &stubProvider{}
	results := make(chan agentbackend.TurnResult, 64)
	opts := agentbackend.Options{
		Model:        agentbackend.ModelConfig{Provider: "stub", Model: "stub-model", DisplayName: "Stub Model"},
		Provider:     provider,
		Adapter:      adapter,
		EventOptions: agentbackend.EventOptions{DisableCoalescing: true},
		Getenv:       func(string) (string, bool) { return "", false },
		OnTurnResult: func(result agentbackend.TurnResult) {
			results <- result
		},
	}
	if configure != nil {
		configure(&opts, adapter, provider)
	}
	b, err := agentbackend.New(context.Background(), opts)
	if err != nil {
		t.Fatalf("agentbackend.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = b.Close(ctx)
	})
	return b, adapter, provider, results
}

func waitSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(waitTimeout):
		t.Fatalf("timed out waiting for %s", desc)
	}
}

func waitInt(t *testing.T, ch <-chan int, desc string) int {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(waitTimeout):
		t.Fatalf("timed out waiting for %s", desc)
		return 0
	}
}

func waitResult(t *testing.T, ch <-chan agentbackend.TurnResult, desc string, pred func(agentbackend.TurnResult) bool) agentbackend.TurnResult {
	t.Helper()
	deadline := time.After(waitTimeout)
	for {
		select {
		case res := <-ch:
			if pred == nil || pred(res) {
				return res
			}
		case <-deadline:
			t.Fatalf("timed out waiting for turn result: %s", desc)
		}
	}
}

func TestHandleUserReplyTextInterruptsByDefault(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	var firstOnce, secondOnce sync.Once
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()

	b, adapter, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			switch call {
			case 0:
				firstOnce.Do(func() { close(firstStarted) })
				// Deliberately ignore ctx: the late response must be discarded
				// by the backend after preemption.
				<-release
				return agentbackend.ProviderTurn{Action: &agentbackend.Action{Type: agentbackend.ActionClick}}, nil
			case 1:
				secondOnce.Do(func() { close(secondStarted) })
				<-release
				return agentbackend.ProviderTurn{FinalAnswer: "reply complete"}, nil
			default:
				return agentbackend.ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, firstStarted, "first provider call")

	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"text","text":"reply"}`))

	// The host never selects a turn policy, so the backend default (interrupt)
	// must supersede the in-flight turn.
	if got := b.Status().TurnPolicy; got != agentbackend.TurnPolicyInterrupt {
		t.Fatalf("turn policy = %q, want %q", got, agentbackend.TurnPolicyInterrupt)
	}
	waitResult(t, results, "superseded first turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 1 && res.Status == agentbackend.TurnStatusSuperseded
	})
	snap := b.Status()
	if snap.TurnID != 2 || snap.TurnStatus != agentbackend.TurnStatusRunning || snap.Notice != agentbackend.NoticeNewInputInterrupt {
		t.Fatalf("status after interrupt = %+v", snap)
	}
	if snap.Usage.TurnsStarted != 2 || snap.Usage.TurnsSuperseded != 1 {
		t.Fatalf("usage after interrupt = %+v", snap.Usage)
	}

	waitSignal(t, secondStarted, "second provider call")
	if got := provider.requestAt(t, 1).Input; got != "reply" {
		t.Fatalf("second provider input = %q, want %q", got, "reply")
	}

	releaseAll()
	waitResult(t, results, "completed second turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 2 && res.Status == agentbackend.TurnStatusCompleted
	})
	if got := provider.callCount(); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
	if got := b.Status().Usage.TurnsStarted; got != 2 {
		t.Fatalf("turns started = %d, want 2", got)
	}

	// Close waits for near in-flight turns, so the superseded provider call has
	// returned by the time it completes; its late action must never be submitted.
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closeCancel()
	if err := b.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := adapter.actionCount(); got != 0 {
		t.Fatalf("late superseded action was submitted: %d action(s)", got)
	}
}

func TestHandleUserReplyStopCancelsTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	started := make(chan struct{})
	var startedOnce sync.Once
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	returned := make(chan int, 4)

	b, _, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			startedOnce.Do(func() { close(started) })
			<-release
			returned <- call
			return agentbackend.ProviderTurn{Action: &agentbackend.Action{Type: agentbackend.ActionClick}}, nil
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, started, "first provider call")

	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"quick","quickReply":"stop"}`))

	waitResult(t, results, "cancelled turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 1 && res.Status == agentbackend.TurnStatusCancelled
	})
	snap := b.Status()
	if snap.TurnStatus != agentbackend.TurnStatusCancelled || snap.State != agentbackend.StatePaused || snap.Notice != agentbackend.NoticeCancelled {
		t.Fatalf("status after stop = %+v", snap)
	}
	if snap.Usage.TurnsCancelled != 1 || snap.Usage.TurnsStarted != 1 {
		t.Fatalf("usage after stop = %+v", snap.Usage)
	}

	releaseAll()
	if call := waitInt(t, returned, "blocked provider call to return"); call != 0 {
		t.Fatalf("blocked provider call index = %d, want 0", call)
	}
	if got := provider.callCount(); got != 1 {
		t.Fatalf("provider calls after stop = %d, want 1", got)
	}
}

func TestHandleUserReplyIgnoreAndInvalidPayloadsAreInert(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	started := make(chan struct{})
	var startedOnce sync.Once
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()

	b, _, provider, _ := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			startedOnce.Do(func() { close(started) })
			<-release
			return agentbackend.ProviderTurn{FinalAnswer: "done"}, nil
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, started, "first provider call")
	baseline := b.Status()

	cases := []struct {
		name string
		raw  string
	}{
		{"ignore", `{"version":1,"kind":"quick","quickReply":"ignore"}`},
		{"version 2", `{"version":2,"kind":"text","text":"hello"}`},
		{"unknown kind", `{"version":1,"kind":"unknown"}`},
		{"empty text", `{"version":1,"kind":"text","text":"   "}`},
		{"oversized text", fmt.Sprintf(`{"version":1,"kind":"text","text":%q}`, strings.Repeat("a", 501))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handleUserReply(ctx, b, json.RawMessage(tc.raw))
			if got := b.Status(); !reflect.DeepEqual(got, baseline) {
				t.Fatalf("status changed after %s reply:\n got: %+v\nwant: %+v", tc.name, got, baseline)
			}
			if got := provider.callCount(); got != 1 {
				t.Fatalf("provider calls after %s reply = %d, want 1", tc.name, got)
			}
		})
	}
}

func TestHandleUserReplyQuickAckAndClarifyMapToSubmitInput(t *testing.T) {
	cases := []struct {
		name       string
		quickReply string
		want       []string
	}{
		{"ack", "ack", []string{"确认", "知道了"}},
		{"clarify", "clarify", []string{"需要澄清"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			started := make(chan int, 8)
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
			defer releaseAll()

			b, _, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
				p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
					started <- call
					<-release
					return agentbackend.ProviderTurn{FinalAnswer: fmt.Sprintf("done-%d", call)}, nil
				}
			})

			if err := b.SubmitInput(ctx, "first"); err != nil {
				t.Fatalf("SubmitInput(first): %v", err)
			}
			if call := waitInt(t, started, "first provider call"); call != 0 {
				t.Fatalf("first provider call index = %d, want 0", call)
			}

			handleUserReply(ctx, b, json.RawMessage(fmt.Sprintf(`{"version":1,"kind":"quick","quickReply":%q}`, tc.quickReply)))

			if call := waitInt(t, started, "second provider call"); call != 1 {
				t.Fatalf("second provider call index = %d, want 1", call)
			}
			input := provider.requestAt(t, 1).Input
			for _, want := range tc.want {
				if !strings.Contains(input, want) {
					t.Fatalf("provider input %q does not contain %q", input, want)
				}
			}

			releaseAll()
			waitResult(t, results, "completed second turn", func(res agentbackend.TurnResult) bool {
				return res.TurnID == 2 && res.Status == agentbackend.TurnStatusCompleted
			})
			if got := b.Status().Usage.TurnsStarted; got != 2 {
				t.Fatalf("turns started = %d, want 2", got)
			}
		})
	}
}

func TestParseInteractiveTaskCommand(t *testing.T) {
	maxText := strings.Repeat("a", maxInteractiveTaskRunes)
	cases := []struct {
		name      string
		cmd       stdinCommand
		wantText  string
		wantCode  string
		wantError bool
	}{
		{"task", stdinCommand{Type: "task", Task: "  do it  "}, "do it", "", false},
		{"text", stdinCommand{Type: "text", Text: "  hello  "}, "hello", "", false},
		{"empty task", stdinCommand{Type: "task", Task: "   "}, "", "host/invalid_input", true},
		{"empty text", stdinCommand{Type: "text", Text: ""}, "", "host/invalid_input", true},
		{"max length", stdinCommand{Type: "task", Task: maxText}, maxText, "", false},
		{"too long", stdinCommand{Type: "task", Task: maxText + "b"}, "", "host/invalid_input", true},
		{"unicode max runes", stdinCommand{Type: "text", Text: strings.Repeat("界", maxInteractiveTaskRunes)}, strings.Repeat("界", maxInteractiveTaskRunes), "", false},
		{"unicode too many runes", stdinCommand{Type: "text", Text: strings.Repeat("界", maxInteractiveTaskRunes+1)}, "", "host/invalid_input", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, code, message := parseInteractiveTaskCommand(tc.cmd)
			if tc.wantError {
				if code != tc.wantCode {
					t.Fatalf("parseInteractiveTaskCommand(%+v) code = %q, want %q", tc.cmd, code, tc.wantCode)
				}
				if message == "" {
					t.Fatalf("parseInteractiveTaskCommand(%+v) returned empty error message", tc.cmd)
				}
				if text != "" {
					t.Fatalf("parseInteractiveTaskCommand(%+v) text = %q, want empty", tc.cmd, text)
				}
				return
			}
			if code != "" || message != "" {
				t.Fatalf("parseInteractiveTaskCommand(%+v) = (%q, %q, %q), want valid", tc.cmd, text, code, message)
			}
			if text != tc.wantText {
				t.Fatalf("parseInteractiveTaskCommand(%+v) text = %q, want %q", tc.cmd, text, tc.wantText)
			}
		})
	}
}

func TestInteractiveCapabilitiesLineFormatting(t *testing.T) {
	line := newInteractiveCapabilitiesLine("opencode-go", "subq-savant-1.4-free")
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.ContainsAny(string(raw), "\n\r") {
		t.Fatalf("capabilities JSON is not single-line: %q", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["textInput"] != true || decoded["audioInput"] != false || decoded["audioOutput"] != false ||
		decoded["transport"] != "text" || decoded["provider"] != "opencode-go" ||
		decoded["model"] != "subq-savant-1.4-free" || decoded["realtime"] != false {
		t.Fatalf("capabilities JSON = %#v", decoded)
	}
	for _, unwanted := range []string{"status", "reason"} {
		if _, exists := decoded[unwanted]; exists {
			t.Fatalf("text capabilities unexpectedly included %q: %s", unwanted, raw)
		}
	}
}

func TestEmitInteractiveCapabilitiesLineUsesEmitWriter(t *testing.T) {
	output := captureEmitOutput(t)
	emitInteractiveCapabilities("opencode-go", "model-x")
	got := output()
	if !strings.HasPrefix(got, "CAPABILITIES {") {
		t.Fatalf("capabilities output = %q", got)
	}
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "\n") {
		t.Fatalf("capabilities output is not one line: %q", got)
	}
	if !strings.Contains(got, `"textInput":true`) || !strings.Contains(got, `"audioInput":false`) {
		t.Fatalf("capabilities output missing expected fields: %q", got)
	}
}

func TestHostResultLineFormatting(t *testing.T) {
	okRes := hostResult{
		OK:                    true,
		Provider:              "opencode-go",
		Model:                 "subq-savant-1.4-free",
		SpecVersion:           "0.2",
		FinalAnswer:           "done",
		State:                 "done",
		TurnStatus:            "completed",
		ThinkingSummaryPolicy: thinkingSummaryAuto,
		FramePushMode:         "latest",
		FramePushWindowMs:     3000,
		FramePushMaxFrames:    3,
	}
	line, err := hostResultLine(okRes)
	if err != nil {
		t.Fatalf("hostResultLine: %v", err)
	}
	if strings.ContainsAny(line, "\n\r") {
		t.Fatalf("result JSON is not single-line: %q", line)
	}
	var decoded hostResult
	if err := json.Unmarshal([]byte(line), &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !decoded.OK || decoded.FinalAnswer != "done" || decoded.Provider != "opencode-go" ||
		decoded.Model != "subq-savant-1.4-free" || decoded.SpecVersion != "0.2" ||
		decoded.State != "done" || decoded.TurnStatus != "completed" ||
		decoded.FramePushMode != "latest" || decoded.FramePushWindowMs != 3000 ||
		decoded.FramePushMaxFrames != 3 || decoded.ThinkingSummaryPolicy != thinkingSummaryAuto {
		t.Fatalf("decoded result = %+v", decoded)
	}

	errRes := hostResult{
		Provider:     "opencode-go",
		Model:        "subq-savant-1.4-free",
		SpecVersion:  "0.2",
		ErrorCode:    "host/busy",
		ErrorMessage: "a task is already running",
	}
	line, err = hostResultLine(errRes)
	if err != nil {
		t.Fatalf("hostResultLine error result: %v", err)
	}
	if strings.ContainsAny(line, "\n\r") {
		t.Fatalf("error result JSON is not single-line: %q", line)
	}
	decoded = hostResult{}
	if err := json.Unmarshal([]byte(line), &decoded); err != nil {
		t.Fatalf("json.Unmarshal error result: %v", err)
	}
	if decoded.OK || decoded.ErrorCode != "host/busy" || decoded.ErrorMessage != "a task is already running" {
		t.Fatalf("decoded error result = %+v", decoded)
	}
}

func TestReadStdinLinesBoundedScanner(t *testing.T) {
	lines := readStdinLines(strings.NewReader("{\"type\":\"text\",\"text\":\"hi\"}\n\n{\"type\":\"quit\"}\n"), 1024)
	var got []string
	for line := range lines {
		if line.err != nil {
			t.Fatalf("unexpected scanner error: %v", line.err)
		}
		got = append(got, line.text)
	}
	want := []string{`{"type":"text","text":"hi"}`, "", `{"type":"quit"}`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %#v, want %#v", got, want)
	}

	tooLong := readStdinLines(strings.NewReader(strings.Repeat("a", 32)+"\n"), 16)
	var scannerErr error
	for line := range tooLong {
		if line.err != nil {
			scannerErr = line.err
		}
	}
	if scannerErr == nil {
		t.Fatal("expected bounded scanner error for oversized line")
	}
}

func TestParseTurnPolicy(t *testing.T) {
	cases := []struct {
		raw  string
		want agentbackend.TurnPolicy
	}{
		{"interrupt", agentbackend.TurnPolicyInterrupt},
		{"queue", agentbackend.TurnPolicyQueue},
		{" QUEUE ", agentbackend.TurnPolicyQueue},
	}
	for _, tc := range cases {
		got, err := parseTurnPolicy(tc.raw)
		if err != nil {
			t.Fatalf("parseTurnPolicy(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("parseTurnPolicy(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if got, err := parseTurnPolicy("stop"); err == nil {
		t.Fatalf("parseTurnPolicy(stop) = %q, want error", got)
	}
}

func TestParseThinkingSummaryPolicy(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"auto", "auto"},
		{"AUTO", "auto"},
		{" off ", "off"},
		{"Off", "off"},
	}
	for _, tc := range cases {
		got, err := parseThinkingSummaryPolicy(tc.raw)
		if err != nil {
			t.Fatalf("parseThinkingSummaryPolicy(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("parseThinkingSummaryPolicy(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	for _, raw := range []string{"", "on", "summary", "yes"} {
		if got, err := parseThinkingSummaryPolicy(raw); err == nil {
			t.Fatalf("parseThinkingSummaryPolicy(%q) = %q, want error", raw, got)
		}
	}
}

func TestReasoningLogPathFromEnv(t *testing.T) {
	t.Setenv("OCU_DAILY_LOG_DIR", "")
	if got := reasoningLogPathFromEnv(true, ""); got != "" {
		t.Fatalf("empty log dir should disable reasoning log, got %q", got)
	}
	dir := filepath.Join(t.TempDir(), "daily logs")
	t.Setenv("OCU_DAILY_LOG_DIR", dir)
	want := filepath.Join(dir, "daily-reasoning.log")
	if got := reasoningLogPathFromEnv(true, ""); got != want {
		t.Fatalf("enabled path = %q, want %q", got, want)
	}
	if got := reasoningLogPathFromEnv(true, "low"); got != want {
		t.Fatalf("enabled low path = %q, want %q", got, want)
	}
	if got := reasoningLogPathFromEnv(false, ""); got != "" {
		t.Fatalf("disabled flag path = %q, want empty", got)
	}
	if got := reasoningLogPathFromEnv(true, "none"); got != "" {
		t.Fatalf("reasoning none path = %q, want empty", got)
	}
	if got := reasoningLogPathFromEnv(true, " NONE "); got != "" {
		t.Fatalf("normalized reasoning none path = %q, want empty", got)
	}
}

func TestThinkingSummaryLimitations(t *testing.T) {
	cases := []struct {
		name      string
		policy    string
		reasoning string
		want      []string
	}{
		{"off disables summary", "off", "", []string{"thinking_summary_unavailable"}},
		{"off and none dedup", "off", "none", []string{"thinking_summary_unavailable"}},
		{"auto with reasoning none", "auto", "none", []string{"thinking_summary_unavailable"}},
		{"auto with normalized none", "auto", " NONE ", []string{"thinking_summary_unavailable"}},
		{"auto with non-none reasoning", "auto", "high", nil},
		{"auto with default reasoning", "auto", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := thinkingSummaryLimitations(tc.policy, tc.reasoning)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("thinkingSummaryLimitations(%q, %q) = %#v, want %#v", tc.policy, tc.reasoning, got, tc.want)
			}
		})
	}
}

func TestHostResultJSONIncludesFramePushPolicy(t *testing.T) {
	res := hostResult{
		OK:                 true,
		FramePushMode:      string(agentbackend.FramePushWindow),
		FramePushWindowMs:  3000,
		FramePushMaxFrames: 3,
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got := decoded["framePushMode"]; got != "window" {
		t.Fatalf("framePushMode = %#v, want window", got)
	}
	if got := decoded["framePushWindowMs"]; got != float64(3000) {
		t.Fatalf("framePushWindowMs = %#v, want 3000", got)
	}
	if got := decoded["framePushMaxFrames"]; got != float64(3) {
		t.Fatalf("framePushMaxFrames = %#v, want 3", got)
	}
}

func TestHostResultJSONIncludesThinkingSummaryPolicyAndLimitations(t *testing.T) {
	off := hostResult{
		OK:                    true,
		ThinkingSummaryPolicy: thinkingSummaryOff,
		Limitations:           thinkingSummaryLimitations(thinkingSummaryOff, "high"),
	}
	raw, err := json.Marshal(off)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got := decoded["thinkingSummaryPolicy"]; got != "off" {
		t.Fatalf("thinkingSummaryPolicy = %#v, want %q", got, "off")
	}
	lims, ok := decoded["limitations"].([]any)
	if !ok || len(lims) != 1 || lims[0] != "thinking_summary_unavailable" {
		t.Fatalf("limitations = %#v, want [%q]", decoded["limitations"], "thinking_summary_unavailable")
	}

	auto := hostResult{
		OK:                    true,
		ThinkingSummaryPolicy: thinkingSummaryAuto,
		Limitations:           thinkingSummaryLimitations(thinkingSummaryAuto, "high"),
	}
	raw, err = json.Marshal(auto)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	decoded = nil
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got := decoded["thinkingSummaryPolicy"]; got != "auto" {
		t.Fatalf("thinkingSummaryPolicy = %#v, want %q", got, "auto")
	}
	if _, exists := decoded["limitations"]; exists {
		t.Fatalf("limitations should be omitted when summary is available: %s", raw)
	}
}

func TestRuntimeThinkingSummaryStateAllowlistAndEffectiveHelpers(t *testing.T) {
	st := newRuntimeThinkingSummaryState()
	if got := effectiveThinkingSummaryPolicy(thinkingSummaryAuto, st); got != thinkingSummaryAuto {
		t.Fatalf("default effective policy = %q, want auto", got)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", st); got != nil {
		t.Fatalf("default limitations = %#v, want nil", got)
	}

	// Old runtime result without additive fields leaves state unchanged.
	st.applyOverlayStatusResult(json.RawMessage(`{"ok":true,"version":1,"delivered":1}`))
	if got := st.overlayStatusPolicy(); got != thinkingSummaryAuto {
		t.Fatalf("old result changed runtime policy to %q", got)
	}
	if got := st.reportedLimitations(); got != nil {
		t.Fatalf("old result changed runtime limitations to %#v", got)
	}

	// Malformed or non-object results are ignored.
	for _, raw := range []string{`not json`, `[]`, `null`, `"x"`, ``} {
		st.applyOverlayStatusResult(json.RawMessage(raw))
		if got := effectiveThinkingSummaryPolicy(thinkingSummaryAuto, st); got != thinkingSummaryAuto {
			t.Fatalf("malformed result %q changed effective policy to %q", raw, got)
		}
	}

	// Allowlisted runtime off and limitation are learned; unknown/malformed
	// entries and fields are ignored.
	st.applyOverlayStatusResult(json.RawMessage(`{
		"ok": true,
		"thinkingSummaryPolicy": "off",
		"limitations": ["thinking_summary_unavailable", "unknown_limit", 42, {"x":1}],
		"extraUnknown": {"nested": true}
	}`))
	if got := st.overlayStatusPolicy(); got != thinkingSummaryOff {
		t.Fatalf("runtime policy = %q, want off", got)
	}
	if got := st.reportedLimitations(); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("runtime limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}
	if got := effectiveThinkingSummaryPolicy(thinkingSummaryAuto, st); got != thinkingSummaryOff {
		t.Fatalf("effective policy with runtime off = %q, want off", got)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", st); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("result limitations with runtime off = %#v", got)
	}

	// Unknown policy string is ignored, preserving the previous policy.
	st.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"bogus","limitations":"bad"}`))
	if got := st.overlayStatusPolicy(); got != thinkingSummaryOff {
		t.Fatalf("unknown policy changed runtime policy to %q", got)
	}
	if got := st.reportedLimitations(); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("malformed limitations cleared runtime limitations: %#v", got)
	}

	// A genuine auto result clears the runtime limitation.
	st.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"auto","limitations":[]}`))
	if got := effectiveThinkingSummaryPolicy(thinkingSummaryAuto, st); got != thinkingSummaryAuto {
		t.Fatalf("effective policy after runtime auto = %q, want auto", got)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", st); got != nil {
		t.Fatalf("result limitations after runtime auto = %#v, want nil", got)
	}

	// Host off and runtime off dedupe with reasoning=none limitation.
	offState := newRuntimeThinkingSummaryState()
	offState.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"off","limitations":["thinking_summary_unavailable"]}`))
	if got := effectiveThinkingSummaryPolicy(thinkingSummaryOff, newRuntimeThinkingSummaryState()); got != thinkingSummaryOff {
		t.Fatalf("host off effective policy = %q, want off", got)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryOff, "none", offState); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("deduped limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "none", newRuntimeThinkingSummaryState()); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("reasoning none limitations = %#v", got)
	}
}

func TestThinkingSummaryResultLimitationsRuntimeOffAbsentOrEmptyLimitations(t *testing.T) {
	// Runtime off with limitations field absent must still report the
	// limitation honestly, deduped, and ignore unknown runtime codes.
	absent := newRuntimeThinkingSummaryState()
	absent.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"off"}`))
	if got := effectiveThinkingSummaryPolicy(thinkingSummaryAuto, absent); got != thinkingSummaryOff {
		t.Fatalf("effective policy with runtime off and absent limitations = %q, want off", got)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", absent); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("limitations with runtime off and absent limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}

	empty := newRuntimeThinkingSummaryState()
	empty.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"off","limitations":[]}`))
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", empty); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("limitations with runtime off and empty limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}

	// Dedupes across host off, reasoning none, runtime off, and a reported
	// allowlisted runtime limitation while ignoring unknown limitation codes.
	dedupe := newRuntimeThinkingSummaryState()
	dedupe.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"off","limitations":["unknown_limit","thinking_summary_unavailable"]}`))
	if got := thinkingSummaryResultLimitations(thinkingSummaryOff, "none", dedupe); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("deduped limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "none", absent); !reflect.DeepEqual(got, []string{thinkingSummaryUnavailableCode}) {
		t.Fatalf("runtime off + reasoning none limitations = %#v, want [%s]", got, thinkingSummaryUnavailableCode)
	}
	unknownOnly := newRuntimeThinkingSummaryState()
	unknownOnly.applyOverlayStatusResult(json.RawMessage(`{"thinkingSummaryPolicy":"auto","limitations":["unknown_limit"]}`))
	if got := thinkingSummaryResultLimitations(thinkingSummaryAuto, "high", unknownOnly); got != nil {
		t.Fatalf("unknown runtime limitation leaked into result: %#v", got)
	}
}

func TestOverlayStatusParamsRespectsThinkingSummaryPolicy(t *testing.T) {
	updated := time.Date(2026, 12, 20, 12, 0, 0, 123456700, time.UTC)
	snapshot := agentbackend.StatusSnapshot{
		State:     agentbackend.StateThinking,
		TurnID:    9,
		UpdatedAt: updated,
		LLM: &agentbackend.LLMStatus{
			Version:         agentbackend.LLMStatusSchemaVersion,
			Phase:           agentbackend.PhaseThinking,
			TurnID:          3,
			Step:            2,
			Seq:             5,
			ThinkingSummary: "real thinking summary",
			UpdatedAt:       updated,
		},
	}

	autoParams := overlayStatusParams(snapshot, thinkingSummaryAuto)
	if autoParams["version"] != 1 || autoParams["phase"] != "thinking" ||
		autoParams["thinkingSummary"] != "real thinking summary" ||
		fmt.Sprint(autoParams["turnId"]) != "3" ||
		fmt.Sprint(autoParams["step"]) != "2" ||
		fmt.Sprint(autoParams["seq"]) != "5" ||
		autoParams["updatedAt"] != updated.Format(time.RFC3339Nano) {
		t.Fatalf("auto overlayStatusParams = %#v", autoParams)
	}
	// Calling with only a snapshot preserves the legacy default auto behavior.
	if got := overlayStatusParams(snapshot)["thinkingSummary"]; got != "real thinking summary" {
		t.Fatalf("default overlayStatusParams summary = %#v", got)
	}

	offParams := overlayStatusParams(snapshot, thinkingSummaryOff)
	if _, has := offParams["thinkingSummary"]; has {
		t.Fatalf("off overlayStatusParams leaked summary: %#v", offParams)
	}
	if offParams["version"] != 1 || offParams["phase"] != "thinking" ||
		fmt.Sprint(offParams["turnId"]) != "3" ||
		fmt.Sprint(offParams["step"]) != "2" ||
		fmt.Sprint(offParams["seq"]) != "5" ||
		offParams["updatedAt"] != updated.Format(time.RFC3339Nano) {
		t.Fatalf("off overlayStatusParams metadata changed: %#v", offParams)
	}

	// Empty summary or non-thinking phase never fabricates a summary.
	emptySnapshot := snapshot
	emptyLLM := *snapshot.LLM
	emptyLLM.ThinkingSummary = ""
	emptySnapshot.LLM = &emptyLLM
	if _, has := overlayStatusParams(emptySnapshot, thinkingSummaryAuto)["thinkingSummary"]; has {
		t.Fatal("empty summary fabricated thinkingSummary")
	}
	designSnapshot := snapshot
	designLLM := *snapshot.LLM
	designLLM.Phase = agentbackend.PhaseDesigningAction
	designSnapshot.LLM = &designLLM
	designParams := overlayStatusParams(designSnapshot, thinkingSummaryAuto)
	if designParams["phase"] != "designing_action" {
		t.Fatalf("designing phase = %#v", designParams["phase"])
	}
	if _, has := designParams["thinkingSummary"]; has {
		t.Fatalf("non-thinking phase injected summary: %#v", designParams)
	}
}

func TestOverlayPhaseHidesCoarseThinkingUntilProviderPhase(t *testing.T) {
	waitingFT := &agentbackend.LLMStatus{
		Version: agentbackend.LLMStatusSchemaVersion,
		Phase:   agentbackend.PhaseWaitingFT,
		TurnID:  7,
		Step:    1,
		Seq:     1,
	}
	cases := []struct {
		name string
		snap agentbackend.StatusSnapshot
		want string
	}{
		{
			name: "coarse thinking without llm phase stays hidden",
			snap: agentbackend.StatusSnapshot{State: agentbackend.StateThinking},
			want: "idle",
		},
		{
			name: "llm waiting_ft wins over coarse thinking",
			snap: agentbackend.StatusSnapshot{State: agentbackend.StateThinking, LLM: waitingFT},
			want: "waiting_ft",
		},
		{
			name: "llm thinking still displays during streaming",
			snap: agentbackend.StatusSnapshot{
				State: agentbackend.StateThinking,
				LLM:   &agentbackend.LLMStatus{Version: agentbackend.LLMStatusSchemaVersion, Phase: agentbackend.PhaseThinking},
			},
			want: "thinking",
		},
		{
			name: "llm designing_action still displays",
			snap: agentbackend.StatusSnapshot{
				State: agentbackend.StateThinking,
				LLM:   &agentbackend.LLMStatus{Version: agentbackend.LLMStatusSchemaVersion, Phase: agentbackend.PhaseDesigningAction},
			},
			want: "designing_action",
		},
		{
			name: "invalid llm phase does not fall back to coarse thinking",
			snap: agentbackend.StatusSnapshot{
				State: agentbackend.StateThinking,
				LLM:   &agentbackend.LLMStatus{Version: agentbackend.LLMStatusSchemaVersion, Phase: agentbackend.ProviderPhase("bogus")},
			},
			want: "idle",
		},
		{
			name: "other coarse states remain mapped",
			snap: agentbackend.StatusSnapshot{State: agentbackend.StateRequestingImages},
			want: "requesting_images",
		},
		{
			name: "unknown coarse state stays unavailable",
			snap: agentbackend.StatusSnapshot{State: agentbackend.State("invented")},
			want: "unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := overlayPhaseForSnapshot(tc.snap); got != tc.want {
				t.Fatalf("overlayPhaseForSnapshot() = %q, want %q", got, tc.want)
			}
		})
	}

	// The overlay.status payload uses the same mapping and never injects a
	// thinking summary for the hidden initial state or the waiting phase.
	thinkingNoLLM := agentbackend.StatusSnapshot{State: agentbackend.StateThinking, UpdatedAt: time.Now().UTC()}
	if got := overlayStatusParams(thinkingNoLLM)["phase"]; got != "idle" {
		t.Fatalf("overlayStatusParams hidden thinking phase = %#v, want idle", got)
	}
	waitingSnap := agentbackend.StatusSnapshot{State: agentbackend.StateThinking, LLM: waitingFT, UpdatedAt: time.Now().UTC()}
	waitingParams := overlayStatusParams(waitingSnap)
	if waitingParams["phase"] != "waiting_ft" {
		t.Fatalf("overlayStatusParams waiting phase = %#v, want waiting_ft", waitingParams["phase"])
	}
	if _, has := waitingParams["thinkingSummary"]; has {
		t.Fatalf("waiting_ft overlayStatusParams leaked summary: %#v", waitingParams)
	}
}

func TestQueuePolicyReplyIsQueuedThenStartsAfterTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	var firstOnce, secondOnce sync.Once
	releaseFirst := make(chan struct{})
	var releaseFirstOnce sync.Once
	release := func() { releaseFirstOnce.Do(func() { close(releaseFirst) }) }
	defer release()
	releaseSecond := make(chan struct{})
	var releaseSecondOnce sync.Once
	releaseQueued := func() { releaseSecondOnce.Do(func() { close(releaseSecond) }) }
	defer releaseQueued()

	b, _, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		o.TurnPolicy = agentbackend.TurnPolicyQueue
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			switch call {
			case 0:
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
				return agentbackend.ProviderTurn{FinalAnswer: "first done"}, nil
			case 1:
				secondOnce.Do(func() { close(secondStarted) })
				<-releaseSecond
				return agentbackend.ProviderTurn{FinalAnswer: "reply done"}, nil
			default:
				return agentbackend.ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, firstStarted, "first provider call")

	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"text","text":"reply"}`))

	if got := b.Status().TurnPolicy; got != agentbackend.TurnPolicyQueue {
		t.Fatalf("turn policy = %q, want %q", got, agentbackend.TurnPolicyQueue)
	}
	snap := b.Status()
	if snap.TurnID != 1 || snap.TurnStatus != agentbackend.TurnStatusRunning || snap.Notice != agentbackend.NoticeNewInputQueued || snap.QueuedInputs != 1 {
		t.Fatalf("status after queued reply = %+v", snap)
	}
	if snap.Usage.TurnsStarted != 1 || snap.Usage.TurnsSuperseded != 0 {
		t.Fatalf("usage after queued reply = %+v", snap.Usage)
	}
	select {
	case res := <-results:
		t.Fatalf("unexpected turn result while first turn is still running: %+v", res)
	default:
	}
	if got := provider.callCount(); got != 1 {
		t.Fatalf("provider calls after queueing = %d, want 1", got)
	}

	release()
	waitResult(t, results, "completed first turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 1 && res.Status == agentbackend.TurnStatusCompleted
	})
	waitSignal(t, secondStarted, "queued provider call")
	snap = b.Status()
	if snap.TurnID != 2 || snap.TurnStatus != agentbackend.TurnStatusRunning || snap.Notice != agentbackend.NoticeQueuedInputStarted || snap.QueuedInputs != 0 {
		t.Fatalf("status after queued input started = %+v", snap)
	}
	if got := provider.requestAt(t, 1).Input; got != "reply" {
		t.Fatalf("queued provider input = %q, want %q", got, "reply")
	}

	releaseQueued()
	waitResult(t, results, "completed queued turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 2 && res.Status == agentbackend.TurnStatusCompleted
	})
	final := b.Status()
	if final.QueuedInputs != 0 || final.Usage.TurnsStarted != 2 || final.Usage.TurnsCompleted != 2 || final.Usage.TurnsSuperseded != 0 {
		t.Fatalf("final status = %+v", final)
	}
}

func TestQueuePolicyStopCancelsQueuedReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	started := make(chan struct{})
	var startedOnce sync.Once
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	returned := make(chan int, 4)

	b, _, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		o.TurnPolicy = agentbackend.TurnPolicyQueue
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			startedOnce.Do(func() { close(started) })
			<-release
			returned <- call
			return agentbackend.ProviderTurn{FinalAnswer: "done"}, nil
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, started, "first provider call")

	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"text","text":"queued reply"}`))
	if snap := b.Status(); snap.QueuedInputs != 1 || snap.Notice != agentbackend.NoticeNewInputQueued {
		t.Fatalf("status after queued reply = %+v", snap)
	}

	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"quick","quickReply":"stop"}`))

	waitResult(t, results, "cancelled turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 1 && res.Status == agentbackend.TurnStatusCancelled
	})
	snap := b.Status()
	if snap.TurnStatus != agentbackend.TurnStatusCancelled || snap.QueuedInputs != 0 || snap.Notice != agentbackend.NoticeCancelled {
		t.Fatalf("status after stop = %+v", snap)
	}
	if snap.Usage.TurnsStarted != 1 || snap.Usage.TurnsCancelled != 1 {
		t.Fatalf("usage after stop = %+v", snap.Usage)
	}

	releaseAll()
	if call := waitInt(t, returned, "blocked provider call to return"); call != 0 {
		t.Fatalf("blocked provider call index = %d, want 0", call)
	}
	if got := provider.callCount(); got != 1 {
		t.Fatalf("provider calls after stop = %d, want 1", got)
	}
}

func TestWaitTurnQueuePolicyWaitsForQueuedTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	firstStarted := make(chan struct{})
	var firstOnce sync.Once
	releaseFirst := make(chan struct{})
	var releaseFirstOnce sync.Once
	release := func() { releaseFirstOnce.Do(func() { close(releaseFirst) }) }
	defer release()

	b, _, provider, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		o.TurnPolicy = agentbackend.TurnPolicyQueue
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			switch call {
			case 0:
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
				return agentbackend.ProviderTurn{FinalAnswer: "first done"}, nil
			case 1:
				return agentbackend.ProviderTurn{FinalAnswer: "reply done"}, nil
			default:
				return agentbackend.ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})

	if err := b.SubmitInput(ctx, "first"); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, firstStarted, "first provider call")
	handleUserReply(ctx, b, json.RawMessage(`{"version":1,"kind":"text","text":"reply"}`))
	release()

	turn, ok := waitTurn(ctx, b, results)
	if !ok {
		t.Fatal("waitTurn returned no turn")
	}
	if turn.TurnID != 2 || turn.Status != agentbackend.TurnStatusCompleted {
		t.Fatalf("waitTurn returned turn %d/%s, want turn 2 completed", turn.TurnID, turn.Status)
	}
	if got := provider.callCount(); got != 2 {
		t.Fatalf("provider calls = %d, want 2", got)
	}
	if got := b.Status().Usage.TurnsStarted; got != 2 {
		t.Fatalf("turns started = %d, want 2", got)
	}
}

func captureEmitOutput(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	emitMu.Lock()
	prev := emitWriter
	emitWriter = &buf
	emitMu.Unlock()
	t.Cleanup(func() {
		emitMu.Lock()
		emitWriter = prev
		emitMu.Unlock()
	})
	return func() string {
		emitMu.Lock()
		defer emitMu.Unlock()
		return buf.String()
	}
}

func waitOutputContains(t *testing.T, snapshot func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for time.Now().Before(deadline) {
		if strings.Contains(snapshot(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in host event output:\n%s", want, snapshot())
}

func TestStatusNoticeNameCoversKnownNoticesAllowlisted(t *testing.T) {
	cases := []struct {
		name   string
		notice agentbackend.TurnNotice
		want   string
	}{
		{"none", agentbackend.NoticeNone, ""},
		{"interrupt", agentbackend.NoticeNewInputInterrupt, "new_input_interrupt"},
		{"queued", agentbackend.NoticeNewInputQueued, "new_input_queued"},
		{"queued started", agentbackend.NoticeQueuedInputStarted, "queued_input_started"},
		{"cancelled", agentbackend.NoticeCancelled, "cancelled"},
		{"closed", agentbackend.NoticeClosed, "closed"},
		{"unknown", agentbackend.TurnNotice("arbitrary secret notice text"), "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusNoticeName(tc.notice); got != tc.want {
				t.Fatalf("statusNoticeName(%q) = %q, want %q", tc.notice, got, tc.want)
			}
		})
	}
}

func TestQueuePolicyLogsNoticeEventsWithoutSensitiveText(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	var firstOnce, secondOnce sync.Once
	releaseFirst := make(chan struct{})
	var releaseFirstOnce sync.Once
	release := func() { releaseFirstOnce.Do(func() { close(releaseFirst) }) }
	defer release()
	releaseSecond := make(chan struct{})
	var releaseSecondOnce sync.Once
	releaseQueued := func() { releaseSecondOnce.Do(func() { close(releaseSecond) }) }
	defer releaseQueued()

	b, _, _, results := newHostTestBackend(t, func(o *agentbackend.Options, a *stubAdapter, p *stubProvider) {
		o.TurnPolicy = agentbackend.TurnPolicyQueue
		p.fn = func(ctx context.Context, req agentbackend.ProviderRequest, call int) (agentbackend.ProviderTurn, error) {
			switch call {
			case 0:
				firstOnce.Do(func() { close(firstStarted) })
				<-releaseFirst
				return agentbackend.ProviderTurn{FinalAnswer: "first done"}, nil
			case 1:
				secondOnce.Do(func() { close(secondStarted) })
				<-releaseSecond
				return agentbackend.ProviderTurn{FinalAnswer: "reply done"}, nil
			default:
				return agentbackend.ProviderTurn{}, fmt.Errorf("unexpected provider call %d", call)
			}
		}
	})

	statusCh, unsubscribe := b.Subscribe()
	defer unsubscribe()
	logged := make(chan struct{})
	go func() {
		defer close(logged)
		lastNotice := agentbackend.NoticeNone
		for ev := range statusCh {
			lastNotice = logStatusNotice(lastNotice, ev)
		}
	}()
	output := captureEmitOutput(t)

	const sensitiveTask = "SENSITIVE_TASK_TEXT_DO_NOT_LOG"
	const sensitiveReply = "SENSITIVE_REPLY_TEXT_DO_NOT_LOG"
	if err := b.SubmitInput(ctx, sensitiveTask); err != nil {
		t.Fatalf("SubmitInput(first): %v", err)
	}
	waitSignal(t, firstStarted, "first provider call")
	handleUserReply(ctx, b, json.RawMessage(fmt.Sprintf(`{"version":1,"kind":"text","text":%q}`, sensitiveReply)))

	waitOutputContains(t, output, "EVENT notice=new_input_queued\n")
	release()
	waitResult(t, results, "completed first turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 1 && res.Status == agentbackend.TurnStatusCompleted
	})
	waitSignal(t, secondStarted, "queued provider call")
	waitOutputContains(t, output, "EVENT notice=queued_input_started\n")
	releaseQueued()
	waitResult(t, results, "completed queued turn", func(res agentbackend.TurnResult) bool {
		return res.TurnID == 2 && res.Status == agentbackend.TurnStatusCompleted
	})

	unsubscribe()
	waitSignal(t, logged, "status logger exit")

	out := output()
	for _, bad := range []string{sensitiveTask, sensitiveReply, "stub page content", "arbitrary secret"} {
		if strings.Contains(out, bad) {
			t.Fatalf("host event output leaked %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{"EVENT notice=new_input_queued\n", "EVENT notice=queued_input_started\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("host event output missing %q:\n%s", want, out)
		}
	}
}

func TestSafetyGuardsFlagDefaultsOnAndDisablesBothBackendAndProvider(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("read main.go: %v", err)
	}
	text := string(src)
	if !strings.Contains(text, `flag.Bool("safety-guards", true`) {
		t.Fatal("missing --safety-guards flag defaulting to true")
	}
	if strings.Count(text, "DisableSafetyGuards:") != 2 || strings.Count(text, "!*safetyGuards") < 2 {
		t.Fatalf("want DisableSafetyGuards wired into both provider and backend (fields=%d uses=%d)",
			strings.Count(text, "DisableSafetyGuards:"), strings.Count(text, "!*safetyGuards"))
	}
}
