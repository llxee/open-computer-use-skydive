package realtimelink

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeSession struct {
	mu            sync.Mutex
	events        chan RealtimeEvent
	sentTexts     []string
	toolResults   []RealtimeToolResult
	delivered     []deliveredTaskResult
	cancelReasons []string
	closed        bool
	closeReason   string
}

type deliveredTaskResult struct {
	taskID string
	result TaskResult
}

func newFakeSession() *fakeSession {
	return &fakeSession{events: make(chan RealtimeEvent, 64)}
}

func (s *fakeSession) SendUserText(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentTexts = append(s.sentTexts, text)
	return nil
}

func (s *fakeSession) SendToolResult(callID string, result RealtimeToolResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.toolResults = append(s.toolResults, result)
	return nil
}

func (s *fakeSession) CancelResponse(reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelReasons = append(s.cancelReasons, reason)
	return nil
}

func (s *fakeSession) Close(reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.closeReason = reason
	return nil
}

func (s *fakeSession) Events() <-chan RealtimeEvent { return s.events }

func (s *fakeSession) DeliverTaskResult(taskID string, result TaskResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delivered = append(s.delivered, deliveredTaskResult{taskID: taskID, result: result})
	return nil
}

func (s *fakeSession) emit(ev RealtimeEvent) {
	s.events <- ev
}

func (s *fakeSession) toolResultsSnapshot() []RealtimeToolResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]RealtimeToolResult(nil), s.toolResults...)
}

func (s *fakeSession) deliveredSnapshot() []deliveredTaskResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]deliveredTaskResult(nil), s.delivered...)
}

func (s *fakeSession) state() (bool, string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed, s.closeReason, append([]string(nil), s.sentTexts...)
}

type fakeProvider struct {
	name    string
	caps    RealtimeCapabilities
	session RealtimeSession
	openCfg RealtimeSessionConfig
	openErr error
	mu      sync.Mutex
}

func (p *fakeProvider) Name() string                       { return p.name }
func (p *fakeProvider) Capabilities() RealtimeCapabilities { return p.caps }
func (p *fakeProvider) Open(ctx context.Context, cfg RealtimeSessionConfig) (RealtimeSession, error) {
	p.mu.Lock()
	p.openCfg = cfg
	p.mu.Unlock()
	if p.openErr != nil {
		return nil, p.openErr
	}
	return p.session, nil
}

type fakeOperator struct {
	mu          sync.Mutex
	submitted   []string
	cancelCount int
	status      TaskStatus
	results     chan TaskResult
	submitErr   error
	cancelErr   error
}

func newFakeOperator() *fakeOperator {
	return &fakeOperator{results: make(chan TaskResult, 16)}
}

func (o *fakeOperator) SubmitTask(ctx context.Context, objective string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.submitErr != nil {
		return o.submitErr
	}
	o.submitted = append(o.submitted, objective)
	return nil
}

func (o *fakeOperator) CancelTask(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cancelCount++
	return o.cancelErr
}

func (o *fakeOperator) Status() TaskStatus {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.status
}

func (o *fakeOperator) Results() <-chan TaskResult { return o.results }

func (o *fakeOperator) submittedSnapshot() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.submitted...)
}

func (o *fakeOperator) cancelCountValue() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cancelCount
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newTestBridge(t *testing.T, maxResultChars int) (*Bridge, *fakeSession, *fakeOperator, *fakeProvider) {
	t.Helper()
	session := newFakeSession()
	provider := &fakeProvider{
		name:    "fake-realtime",
		caps:    RealtimeCapabilities{Status: StatusAvailable, Transport: TransportWS, VideoInput: true, Tools: true, MaxVideoFps: 2, AudioInput: false, AudioOutput: false},
		session: session,
	}
	operator := newFakeOperator()
	bridge, err := NewBridge(BridgeConfig{
		Provider:       provider,
		Operator:       operator,
		MaxResultChars: maxResultChars,
		Session: RealtimeSessionConfig{
			Model: "fake-model",
			Video: RealtimeVideoConfig{Source: "screen", Codec: "jpeg", MaxFps: 2},
		},
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = bridge.Close(ctx, "test_cleanup")
	})
	return bridge, session, operator, provider
}

func TestBridgeRunTaskStatusStopAndResultDelivery(t *testing.T) {
	bridge, session, operator, provider := newTestBridge(t, 300)
	tools := provider.openCfg.Tools
	if len(tools) != 3 || tools[0].Name != ToolRunTask || tools[1].Name != ToolGetStatus || tools[2].Name != ToolStop {
		t.Fatalf("tools = %+v", tools)
	}
	if tools[0].ExecutionMode != ToolModeAsyncEffect || tools[0].ReadOnly ||
		tools[1].ExecutionMode != ToolModeAsyncQuery || !tools[1].ReadOnly ||
		tools[2].ExecutionMode != ToolModeSync || tools[2].ReadOnly {
		t.Fatalf("tool modes/readOnly = %+v", tools)
	}

	operator.mu.Lock()
	operator.status = TaskStatus{State: string("acting"), TurnStatus: string("running"), QueuedInputs: 1, HasActiveAction: true}
	operator.mu.Unlock()

	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-1", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"open the browser"}`)})
	waitUntil(t, 2*time.Second, "run_task submit", func() bool { return len(operator.submittedSnapshot()) == 1 })
	if got := operator.submittedSnapshot()[0]; got != "open the browser" {
		t.Fatalf("submitted objective = %q", got)
	}
	waitUntil(t, 2*time.Second, "run_task tool result", func() bool { return len(session.toolResultsSnapshot()) == 1 })
	first := session.toolResultsSnapshot()[0]
	if first.CallID != "call-1" {
		t.Fatalf("tool result callID = %q", first.CallID)
	}
	var accepted toolTaskResult
	if err := json.Unmarshal([]byte(first.Output), &accepted); err != nil {
		t.Fatalf("decode accepted result: %v (%s)", err, first.Output)
	}
	if accepted.TaskID != "task-1" || accepted.Status != TaskStatusAccepted {
		t.Fatalf("accepted result = %+v", accepted)
	}

	// Duplicate call_id is ignored (no second execution, no duplicate result).
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-1", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"duplicate"}`)})
	time.Sleep(80 * time.Millisecond)
	if got := operator.submittedSnapshot(); len(got) != 1 {
		t.Fatalf("duplicate call submitted again: %+v", got)
	}
	if got := session.toolResultsSnapshot(); len(got) != 1 {
		t.Fatalf("duplicate call produced result: %+v", got)
	}

	// A second task while one is active returns already_running without submitting.
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-2", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"second task"}`)})
	waitUntil(t, 2*time.Second, "already_running result", func() bool { return len(session.toolResultsSnapshot()) == 2 })
	var already toolTaskResult
	if err := json.Unmarshal([]byte(session.toolResultsSnapshot()[1].Output), &already); err != nil {
		t.Fatalf("decode already_running: %v", err)
	}
	if already.TaskID != "task-1" || already.Status != TaskStatusAlreadyRun {
		t.Fatalf("already_running result = %+v", already)
	}
	if got := operator.submittedSnapshot(); len(got) != 1 {
		t.Fatalf("already_running submitted new task: %+v", got)
	}

	// Status tool is sanitized and never contains the objective text.
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-3", Name: ToolGetStatus, Args: json.RawMessage(`{}`)})
	waitUntil(t, 2*time.Second, "get_status result", func() bool { return len(session.toolResultsSnapshot()) == 3 })
	statusOutput := session.toolResultsSnapshot()[2].Output
	if strings.Contains(statusOutput, "open the browser") || strings.Contains(statusOutput, "second task") {
		t.Fatalf("status tool leaked objective: %s", statusOutput)
	}
	var status toolStatusResult
	if err := json.Unmarshal([]byte(statusOutput), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status.TaskID != "task-1" || status.Status != TaskStatusRunning || status.State != "acting" || !status.HasActiveAction || status.QueuedInputs != 1 {
		t.Fatalf("status result = %+v", status)
	}

	// Stop tool cancels operator and clears active task, but does not close the session.
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-4", Name: ToolStop, Args: json.RawMessage(`{}`)})
	waitUntil(t, 2*time.Second, "stop result", func() bool { return len(session.toolResultsSnapshot()) == 4 })
	if operator.cancelCountValue() != 1 {
		t.Fatalf("cancel count = %d, want 1", operator.cancelCountValue())
	}
	var stopped toolTaskResult
	if err := json.Unmarshal([]byte(session.toolResultsSnapshot()[3].Output), &stopped); err != nil {
		t.Fatalf("decode stop result: %v", err)
	}
	if stopped.TaskID != "task-1" || stopped.Status != TaskStatusCancelled {
		t.Fatalf("stop result = %+v", stopped)
	}
	if closed, _, _ := session.state(); closed {
		t.Fatal("ocu_stop closed the realtime session")
	}

	// After stop a new task is accepted.
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "call-5", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"new task"}`)})
	waitUntil(t, 2*time.Second, "new task submit", func() bool { return len(operator.submittedSnapshot()) == 2 })
	waitUntil(t, 2*time.Second, "new task result", func() bool { return len(session.toolResultsSnapshot()) == 5 })
	if got := operator.submittedSnapshot()[1]; got != "new task" {
		t.Fatalf("second submitted objective = %q", got)
	}
	var accepted2 toolTaskResult
	if err := json.Unmarshal([]byte(session.toolResultsSnapshot()[4].Output), &accepted2); err != nil {
		t.Fatalf("decode accepted2: %v", err)
	}
	if accepted2.TaskID != "task-2" || accepted2.Status != TaskStatusAccepted {
		t.Fatalf("accepted2 result = %+v", accepted2)
	}

	// Background result is bounded and delivered to the session.
	operator.results <- TaskResult{Status: TaskStatusCompleted, FinalAnswer: "done " + strings.Repeat("x", 1000)}
	waitUntil(t, 2*time.Second, "task result delivery", func() bool { return len(session.deliveredSnapshot()) == 1 })
	delivered := session.deliveredSnapshot()[0]
	if delivered.taskID != "task-2" || delivered.result.Status != TaskStatusCompleted {
		t.Fatalf("delivered result = %+v", delivered)
	}
	if len([]rune(delivered.result.FinalAnswer)) > 300 || !strings.HasSuffix(delivered.result.FinalAnswer, "...") {
		t.Fatalf("finalAnswer not bounded: len=%d", len([]rune(delivered.result.FinalAnswer)))
	}

	session.emit(RealtimeEvent{Kind: EventUsage, Usage: &RealtimeUsage{InputTokens: 10, OutputTokens: 5, VideoMs: 1200}})
	waitUntil(t, 2*time.Second, "usage recorded", func() bool {
		st := bridge.Status()
		return st.LastUsage != nil && st.LastUsage.InputTokens == 10 && st.LastUsage.OutputTokens == 5
	})
	session.emit(RealtimeEvent{Kind: EventError, ErrorCode: "realtime/upstream_error"})
	waitUntil(t, 2*time.Second, "error recorded", func() bool {
		return bridge.Status().LastErrorCode == "realtime/upstream_error"
	})

	statusSnap := bridge.Status()
	if statusSnap.State != bridgeStateActive || statusSnap.Provider != "fake-realtime" ||
		statusSnap.CompletedTasks != 1 || statusSnap.ToolCalls != 5 || statusSnap.ActiveTaskID != "" {
		t.Fatalf("bridge status = %+v", statusSnap)
	}
	raw, _ := json.Marshal(statusSnap)
	for _, forbidden := range []string{"open the browser", "new task", "fake-secret"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("status leaked %q: %s", forbidden, raw)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := bridge.Close(ctx, "test_done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed, reason, _ := session.state()
	if !closed || reason != "test_done" {
		t.Fatalf("session close state = %v reason=%q", closed, reason)
	}
	if err := bridge.Close(ctx, "again"); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestBridgeToolValidationAndUnavailableOperator(t *testing.T) {
	bridge, session, operator, _ := newTestBridge(t, 0)
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "c1", Name: "perform_action", Args: json.RawMessage(`{"type":"click"}`)})
	waitUntil(t, 2*time.Second, "unknown tool result", func() bool { return len(session.toolResultsSnapshot()) == 1 })
	var res toolTaskResult
	if err := json.Unmarshal([]byte(session.toolResultsSnapshot()[0].Output), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.Status != TaskStatusFailed || res.ErrorCode != "realtime/unknown_tool" {
		t.Fatalf("unknown tool result = %+v", res)
	}

	invalidArgs := []string{`{"objective":""}`, `{"objective":"x","extra":1}`, `{"objective":"` + strings.Repeat("a", MaxObjectiveChars+1) + `"}`}
	for i, args := range invalidArgs {
		callID := "bad-" + string(rune('a'+i))
		session.emit(RealtimeEvent{Kind: EventToolCall, CallID: callID, Name: ToolRunTask, Args: json.RawMessage(args)})
		waitUntil(t, 2*time.Second, "invalid args result "+callID, func() bool { return len(session.toolResultsSnapshot()) == 2+i })
		var out toolTaskResult
		if err := json.Unmarshal([]byte(session.toolResultsSnapshot()[1+i].Output), &out); err != nil {
			t.Fatalf("decode invalid %d: %v", i, err)
		}
		if out.Status != TaskStatusFailed || out.ErrorCode != "realtime/invalid_arguments" {
			t.Fatalf("invalid args %d result = %+v", i, out)
		}
	}
	if got := operator.submittedSnapshot(); len(got) != 0 {
		t.Fatalf("invalid args submitted tasks: %+v", got)
	}

	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "bad-status", Name: ToolGetStatus, Args: json.RawMessage(`{"x":1}`)})
	waitUntil(t, 2*time.Second, "bad status args", func() bool { return len(session.toolResultsSnapshot()) == 5 })
	if !strings.Contains(session.toolResultsSnapshot()[4].Output, "realtime/invalid_arguments") {
		t.Fatalf("bad status result = %s", session.toolResultsSnapshot()[4].Output)
	}
	if operator.cancelCountValue() != 0 {
		t.Fatalf("unexpected cancel call: %d", operator.cancelCountValue())
	}

	// Bridge without an operator reports honest failures and sanitized idle status.
	session2 := newFakeSession()
	bridge2, err := NewBridge(BridgeConfig{
		Provider: &fakeProvider{name: "fake", caps: RealtimeCapabilities{Status: StatusDegraded, Reason: "audio_unavailable"}, session: session2},
	})
	if err != nil {
		t.Fatalf("NewBridge without operator: %v", err)
	}
	if err := bridge2.Start(context.Background()); err != nil {
		t.Fatalf("Start without operator: %v", err)
	}
	t.Cleanup(func() { _ = bridge2.Close(context.Background(), "cleanup") })
	session2.emit(RealtimeEvent{Kind: EventToolCall, CallID: "no-op", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"x"}`)})
	waitUntil(t, 2*time.Second, "operator unavailable result", func() bool { return len(session2.toolResultsSnapshot()) == 1 })
	if !strings.Contains(session2.toolResultsSnapshot()[0].Output, "realtime/operator_unavailable") {
		t.Fatalf("nil operator result = %s", session2.toolResultsSnapshot()[0].Output)
	}
	if bridge2.Capabilities().Status != StatusDegraded || bridge2.Capabilities().Reason != "audio_unavailable" {
		t.Fatalf("capabilities = %+v", bridge2.Capabilities())
	}
	_ = bridge
}

func TestBridgeConfigValidationAndCapabilitiesNormalization(t *testing.T) {
	if _, err := NewBridge(BridgeConfig{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil provider error = %v", err)
	}
	provider := &fakeProvider{name: "fake", session: newFakeSession(), caps: RealtimeCapabilities{Status: "bogus"}}
	if _, err := NewBridge(BridgeConfig{Provider: provider, MaxResultChars: 10}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("bad maxResultChars error = %v", err)
	}
	if _, err := NewBridge(BridgeConfig{Provider: provider, Session: RealtimeSessionConfig{Audio: RealtimeAudioConfig{Enabled: true}}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("audio enabled error = %v", err)
	}
	bridge, err := NewBridge(BridgeConfig{Provider: provider})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if caps := bridge.Capabilities(); caps.Status != StatusUnavailable || caps.Reason != "invalid_capabilities" {
		t.Fatalf("normalized caps = %+v", caps)
	}
	if err := bridge.SendUserText("hello"); err != nil {
		t.Fatalf("SendUserText: %v", err)
	}
	session := provider.session.(*fakeSession)
	closed, _, sent := session.state()
	if closed || len(sent) != 1 || sent[0] != "hello" {
		t.Fatalf("sent texts = %+v closed=%v", sent, closed)
	}
	if err := bridge.SendUserText(""); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("empty SendUserText error = %v", err)
	}
	if err := bridge.CancelResponse("barge_in"); err != nil {
		t.Fatalf("CancelResponse: %v", err)
	}
	if err := bridge.Close(context.Background(), "done"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := bridge.SendUserText("after close"); !errors.Is(err, ErrBridgeState) {
		t.Fatalf("SendUserText after close error = %v", err)
	}
}

type plainSession struct {
	mu        sync.Mutex
	events    chan RealtimeEvent
	sentTexts []string
	closed    bool
}

func (s *plainSession) SendUserText(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentTexts = append(s.sentTexts, text)
	return nil
}
func (s *plainSession) SendToolResult(callID string, result RealtimeToolResult) error { return nil }
func (s *plainSession) CancelResponse(reason string) error                            { return nil }
func (s *plainSession) Close(reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
func (s *plainSession) Events() <-chan RealtimeEvent { return s.events }

func TestBridgeTaskResultFallbackUsesBoundedUserText(t *testing.T) {
	session := &plainSession{events: make(chan RealtimeEvent, 8)}
	operator := newFakeOperator()
	bridge, err := NewBridge(BridgeConfig{
		Provider:       &fakeProvider{name: "fake", caps: RealtimeCapabilities{Status: StatusAvailable}, session: session},
		Operator:       operator,
		MaxResultChars: 300,
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = bridge.Close(context.Background(), "cleanup") })
	session.events <- RealtimeEvent{Kind: EventToolCall, CallID: "c1", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"do it"}`)}
	waitUntil(t, 2*time.Second, "task submit", func() bool { return len(operator.submittedSnapshot()) == 1 })
	operator.results <- TaskResult{Status: "unknown-status", FinalAnswer: "answer\x00" + strings.Repeat("y", 1000), ErrorCode: "BAD CODE!", ErrorMessage: strings.Repeat("e", 1000)}
	waitUntil(t, 2*time.Second, "fallback delivery", func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		return len(session.sentTexts) == 1
	})
	session.mu.Lock()
	text := session.sentTexts[0]
	session.mu.Unlock()
	if !strings.HasPrefix(text, "[background task task-1 failed]") {
		t.Fatalf("fallback text = %q", text)
	}
	if strings.ContainsRune(text, 0) {
		t.Fatalf("fallback text contains NUL: %q", text)
	}
	if len([]rune(text)) > 300 {
		t.Fatalf("fallback text not bounded: %d", len([]rune(text)))
	}
}

type audioFakeSession struct {
	*fakeSession
	mu      sync.Mutex
	frames  []RealtimeAudioFrame
	chunks  chan RealtimeAudioChunk
	stops   chan RealtimeAudioStop
	reports []string
}

func (s *audioFakeSession) SendAudioFrame(frame RealtimeAudioFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, frame)
	return nil
}

func (s *audioFakeSession) AudioChunks() <-chan RealtimeAudioChunk { return s.chunks }

func (s *audioFakeSession) AudioStops() <-chan RealtimeAudioStop { return s.stops }

func (s *audioFakeSession) ReportPlaybackChunk(runID, turnID, chunkID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports = append(s.reports, "chunk:"+runID+":"+turnID+":"+chunkID)
	return nil
}

func (s *audioFakeSession) ReportPlaybackCompleted(runID, turnID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports = append(s.reports, "completed:"+runID+":"+turnID)
	return nil
}

func (s *audioFakeSession) ReportPlaybackStopped(runID, turnID string, playedAudioMs int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reports = append(s.reports, "stopped:"+runID+":"+turnID)
	return nil
}

func TestBridgeAudioCapabilityAndForwarding(t *testing.T) {
	session := &audioFakeSession{
		fakeSession: newFakeSession(),
		chunks:      make(chan RealtimeAudioChunk, 2),
		stops:       make(chan RealtimeAudioStop, 2),
	}
	provider := &fakeProvider{
		name:    "fake-audio",
		caps:    RealtimeCapabilities{Status: StatusAvailable, AudioInput: true, AudioOutput: true, Tools: true},
		session: session,
	}
	bridge, err := NewBridge(BridgeConfig{
		Provider: provider,
		Session: RealtimeSessionConfig{
			Audio: RealtimeAudioConfig{Enabled: true, InputSampleRateHz: 16000, OutputSampleRateHz: 48000},
		},
	})
	if err != nil {
		t.Fatalf("NewBridge with audio capability: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = bridge.Close(context.Background(), "cleanup") })
	frame := RealtimeAudioFrame{Data: []byte{1, 2, 3}, SampleRateHz: 16000, Channels: 1, Format: AudioFormatPCM16}
	if err := bridge.SendAudioFrame(frame); err != nil {
		t.Fatalf("SendAudioFrame: %v", err)
	}
	session.mu.Lock()
	if len(session.frames) != 1 || string(session.frames[0].Data) != string(frame.Data) {
		t.Fatalf("frames = %+v", session.frames)
	}
	session.mu.Unlock()
	if bridge.AudioChunks() == nil || bridge.AudioStops() == nil {
		t.Fatal("AudioChunks/AudioStops should be exposed")
	}
	if err := bridge.ReportPlaybackChunk("r", "t", "c"); err != nil {
		t.Fatalf("ReportPlaybackChunk: %v", err)
	}
	if err := bridge.ReportPlaybackCompleted("r", "t"); err != nil {
		t.Fatalf("ReportPlaybackCompleted: %v", err)
	}
	if err := bridge.ReportPlaybackStopped("r", "t", 10); err != nil {
		t.Fatalf("ReportPlaybackStopped: %v", err)
	}
	session.mu.Lock()
	if len(session.reports) != 3 || session.reports[0] != "chunk:r:t:c" || session.reports[1] != "completed:r:t" || session.reports[2] != "stopped:r:t" {
		t.Fatalf("reports = %+v", session.reports)
	}
	session.mu.Unlock()
}

func TestBridgeOnEventCallbackReceivesEverySessionEventOutsideLocks(t *testing.T) {
	session := newFakeSession()
	operator := newFakeOperator()
	var bridge *Bridge
	var mu sync.Mutex
	var seen []RealtimeEvent
	bridge, err := NewBridge(BridgeConfig{
		Provider: &fakeProvider{
			name:    "fake-realtime",
			caps:    RealtimeCapabilities{Status: StatusAvailable, Tools: true},
			session: session,
		},
		Operator: operator,
		OnEvent: func(ev RealtimeEvent) {
			// Calling bridge status from the callback must not deadlock: the
			// bridge invokes OnEvent outside its locks.
			if bridge != nil {
				_ = bridge.Status()
				_ = bridge.Capabilities()
			}
			mu.Lock()
			seen = append(seen, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	if err := bridge.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = bridge.Close(ctx, "test_cleanup")
	})

	first := []RealtimeEvent{
		{Kind: EventUserTranscript, Text: "hello"},
		{Kind: EventAssistantText, Text: "world"},
		{Kind: EventToolCall, CallID: "c1", Name: ToolGetStatus, Args: json.RawMessage(`{}`)},
		{Kind: EventUsage, Usage: &RealtimeUsage{InputTokens: 3, OutputTokens: 2}},
		{Kind: EventError, ErrorCode: "realtime/upstream_error"},
	}
	for _, ev := range first {
		session.emit(ev)
	}
	waitUntil(t, 2*time.Second, "onEvent callbacks for first events", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == len(first)
	})
	waitUntil(t, 2*time.Second, "tool call still handled", func() bool {
		return len(session.toolResultsSnapshot()) == 1
	})

	mu.Lock()
	got := append([]RealtimeEvent(nil), seen...)
	mu.Unlock()
	for i, want := range first {
		if got[i].Kind != want.Kind || got[i].CallID != want.CallID || got[i].Name != want.Name ||
			got[i].Text != want.Text || got[i].ErrorCode != want.ErrorCode {
			t.Fatalf("callback event %d = %+v, want %+v", i, got[i], want)
		}
	}
	if got[3].Usage == nil || got[3].Usage.InputTokens != 3 {
		t.Fatalf("callback usage event = %+v", got[3])
	}
	if got[2].Args == nil {
		t.Fatalf("callback did not receive raw event args: %+v", got[2])
	}

	session.emit(RealtimeEvent{Kind: EventResponseInterrupted})
	session.emit(RealtimeEvent{Kind: EventSessionClosed})
	waitUntil(t, 2*time.Second, "onEvent callbacks for closing events", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) == len(first)+2
	})
	mu.Lock()
	last := append([]RealtimeEvent(nil), seen[len(first):]...)
	mu.Unlock()
	if last[0].Kind != EventResponseInterrupted || last[1].Kind != EventSessionClosed {
		t.Fatalf("closing callback events = %+v", last)
	}
}

func TestBridgeToolCancelAndSessionClosedCancelTask(t *testing.T) {
	bridge, session, operator, _ := newTestBridge(t, 0)
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "c1", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"work"}`)})
	waitUntil(t, 2*time.Second, "task submit", func() bool { return len(operator.submittedSnapshot()) == 1 })
	session.emit(RealtimeEvent{Kind: EventToolCancel, CallID: "c1"})
	waitUntil(t, 2*time.Second, "tool cancel", func() bool { return operator.cancelCountValue() == 1 })
	waitUntil(t, 2*time.Second, "active cleared", func() bool { return bridge.Status().ActiveTaskID == "" })
	if closed, _, _ := session.state(); closed {
		t.Fatal("tool cancel closed session")
	}

	// Session closed event cancels an active task and marks the bridge closed.
	session.emit(RealtimeEvent{Kind: EventToolCall, CallID: "c2", Name: ToolRunTask, Args: json.RawMessage(`{"objective":"work2"}`)})
	waitUntil(t, 2*time.Second, "task2 submit", func() bool { return len(operator.submittedSnapshot()) == 2 })
	session.emit(RealtimeEvent{Kind: EventSessionClosed})
	waitUntil(t, 2*time.Second, "bridge closed", func() bool { return bridge.Status().State == bridgeStateClosed })
	if operator.cancelCountValue() != 2 {
		t.Fatalf("cancel count after session closed = %d, want 2", operator.cancelCountValue())
	}
	if bridge.Status().ActiveTaskID != "" {
		t.Fatalf("active task not cleared: %+v", bridge.Status())
	}
	if err := bridge.Close(context.Background(), "after_session_closed"); err != nil {
		t.Fatalf("Close after session closed: %v", err)
	}
}
