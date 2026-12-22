package realtimelink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidConfig = errors.New("realtimelink: invalid config")
	ErrBridgeState   = errors.New("realtimelink: invalid bridge state")
)

const (
	bridgeStateIdle     = "idle"
	bridgeStateStarting = "starting"
	bridgeStateActive   = "active"
	bridgeStateClosing  = "closing"
	bridgeStateClosed   = "closed"
)

// BridgeConfig configures a realtimelink Bridge.
type BridgeConfig struct {
	Provider       RealtimeProvider
	Operator       TaskOperator
	Session        RealtimeSessionConfig
	MaxResultChars int
	// OnEvent, when set, is invoked for every session event received by the
	// bridge event loop. It is called outside bridge locks and must be bounded
	// and non-blocking; it must not retain or log sensitive event payloads.
	OnEvent func(RealtimeEvent)
}

// BridgeStatus is a sanitized status summary safe for logs/diagnostics. It
// never contains prompts, screen content, tool arguments or credentials.
type BridgeStatus struct {
	State            string               `json:"state"`
	Provider         string               `json:"provider,omitempty"`
	Model            string               `json:"model,omitempty"`
	Capabilities     RealtimeCapabilities `json:"capabilities"`
	ActiveTaskID     string               `json:"activeTaskId,omitempty"`
	ActiveTaskStatus string               `json:"activeTaskStatus,omitempty"`
	ToolCalls        int                  `json:"toolCalls,omitempty"`
	CompletedTasks   int                  `json:"completedTasks,omitempty"`
	LastErrorCode    string               `json:"lastErrorCode,omitempty"`
	LastUsage        *RealtimeUsage       `json:"lastUsage,omitempty"`
}

type activeTask struct {
	id     string
	status string
	callID string
}

// Bridge connects one foreground realtime provider session to the existing
// half-duplex agentbackend TaskOperator. OS side effects remain exclusively in
// the operator; the realtime model only sees ocu_run_task, ocu_get_status and
// ocu_stop.
type Bridge struct {
	provider       RealtimeProvider
	operator       TaskOperator
	baseConfig     RealtimeSessionConfig
	maxResultChars int
	onEvent        func(RealtimeEvent)

	mu             sync.Mutex
	state          string
	session        RealtimeSession
	capabilities   RealtimeCapabilities
	activeTask     *activeTask
	taskSeq        uint64
	completedTasks int
	toolCalls      int
	lastErrorCode  string
	lastUsage      *RealtimeUsage
	seenCallIDs    map[string]struct{}
	seenOrder      []string
	toolQueue      chan RealtimeEvent
	runCancel      context.CancelFunc
	closing        bool
	closed         bool
	closedCh       chan struct{}
	closeChOnce    sync.Once
	sendMu         sync.Mutex
	wg             sync.WaitGroup
}

// DefaultTools returns the fixed minimal tool set exposed to realtime models.
// It is intentionally narrow: no raw click/type/action tool is exposed.
func DefaultTools() []RealtimeToolSpec {
	return []RealtimeToolSpec{
		{
			Name: ToolRunTask,
			Description: "Delegate a natural-language desktop task to the local Skydive background operator. " +
				"The operator uses the existing observe/action/consent safety path. Returns accepted or already_running with a taskId; " +
				"the result arrives later. Do not use this tool to bypass confirmation or claim success before the result arrives.",
			Parameters: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"objective": map[string]any{"type": "string", "minLength": 1, "maxLength": MaxObjectiveChars}},
				"required":             []string{"objective"},
				"additionalProperties": false,
			},
			ExecutionMode: ToolModeAsyncEffect,
			ReadOnly:      false,
		},
		{
			Name: ToolGetStatus,
			Description: "Return a sanitized background-task status summary (state, turnStatus, queuedInputs, " +
				"awaitingConsent, hasActiveAction). Never returns screen content, prompts, action text or credentials.",
			Parameters: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
			ExecutionMode: ToolModeAsyncQuery,
			ReadOnly:      true,
		},
		{
			Name: ToolStop,
			Description: "Request cancellation of the active background task and queued inputs. " +
				"This does not close the realtime session and does not approve or grant anything.",
			Parameters: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
			ExecutionMode: ToolModeSync,
			ReadOnly:      false,
		},
	}
}

// NewBridge validates config and creates an idle bridge. Start must be called
// to open the provider session.
func NewBridge(cfg BridgeConfig) (*Bridge, error) {
	if cfg.Provider == nil {
		return nil, fmt.Errorf("%w: provider is required", ErrInvalidConfig)
	}
	maxResultChars := cfg.MaxResultChars
	if maxResultChars == 0 {
		maxResultChars = DefaultMaxResultChars
	}
	if maxResultChars < MinMaxResultChars || maxResultChars > MaxMaxResultChars {
		return nil, fmt.Errorf("%w: maxResultChars %d out of range %d..%d", ErrInvalidConfig, maxResultChars, MinMaxResultChars, MaxMaxResultChars)
	}
	caps := normalizeCapabilities(cfg.Provider.Capabilities())
	if cfg.Session.Audio.Enabled && (!caps.AudioInput || !caps.AudioOutput) {
		return nil, fmt.Errorf("%w: audio input/output is unavailable (provider capability)", ErrInvalidConfig)
	}
	sessionCfg := cfg.Session
	sessionCfg.Tools = DefaultTools()
	b := &Bridge{
		provider:       cfg.Provider,
		operator:       cfg.Operator,
		baseConfig:     sessionCfg,
		maxResultChars: maxResultChars,
		onEvent:        cfg.OnEvent,
		state:          bridgeStateIdle,
		capabilities:   caps,
		seenCallIDs:    make(map[string]struct{}),
		toolQueue:      make(chan RealtimeEvent, MaxToolQueue),
		closedCh:       make(chan struct{}),
	}
	return b, nil
}

// Start opens the provider session and starts event/tool/result loops.
func (b *Bridge) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	b.mu.Lock()
	if b.state != bridgeStateIdle {
		b.mu.Unlock()
		return fmt.Errorf("%w: cannot start from state %q", ErrBridgeState, b.state)
	}
	b.state = bridgeStateStarting
	runCtx, cancel := context.WithCancel(ctx)
	b.runCancel = cancel
	cfg := b.baseConfig
	b.mu.Unlock()

	caps := normalizeCapabilities(b.provider.Capabilities())
	session, err := b.provider.Open(runCtx, cfg)
	if err != nil {
		b.mu.Lock()
		b.state = bridgeStateIdle
		b.runCancel = nil
		b.mu.Unlock()
		cancel()
		return err
	}
	if session == nil {
		b.mu.Lock()
		b.state = bridgeStateIdle
		b.runCancel = nil
		b.mu.Unlock()
		cancel()
		return fmt.Errorf("%w: provider returned nil session", ErrInvalidConfig)
	}

	b.mu.Lock()
	if b.closing || b.closed {
		b.mu.Unlock()
		_ = session.Close("bridge_closed")
		cancel()
		return fmt.Errorf("%w: bridge is closing", ErrBridgeState)
	}
	b.session = session
	b.capabilities = caps
	b.state = bridgeStateActive
	b.wg.Add(1)
	go b.eventLoop(runCtx, session)
	b.wg.Add(1)
	go b.toolWorker(runCtx, session)
	if b.operator != nil {
		b.wg.Add(1)
		go b.resultLoop(runCtx, b.operator.Results())
	}
	b.mu.Unlock()
	return nil
}

// Status returns a sanitized bridge status summary.
func (b *Bridge) Status() BridgeStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	caps := cloneCapabilities(b.capabilities)
	st := BridgeStatus{
		State:          b.state,
		Provider:       b.provider.Name(),
		Model:          b.baseConfig.Model,
		Capabilities:   caps,
		ToolCalls:      b.toolCalls,
		CompletedTasks: b.completedTasks,
		LastErrorCode:  b.lastErrorCode,
	}
	if b.activeTask != nil {
		st.ActiveTaskID = b.activeTask.id
		st.ActiveTaskStatus = b.activeTask.status
	}
	if b.lastUsage != nil {
		usage := *b.lastUsage
		st.LastUsage = &usage
	}
	return st
}

// Capabilities returns the normalized provider capability declaration.
func (b *Bridge) Capabilities() RealtimeCapabilities {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneCapabilities(b.capabilities)
}

// SendUserText forwards bounded user text to the active provider session.
func (b *Bridge) SendUserText(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("%w: empty user text", ErrInvalidConfig)
	}
	if utf8.RuneCountInString(text) > 16000 {
		return fmt.Errorf("%w: user text exceeds 16000 characters", ErrInvalidConfig)
	}
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	if err := session.SendUserText(text); err != nil {
		b.recordError("realtime/send_user_text_failed")
		return err
	}
	return nil
}

// CancelResponse asks the provider to cancel the current foreground response.
// It does not cancel the background operator task.
func (b *Bridge) CancelResponse(reason string) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	return session.CancelResponse(reason)
}

// SendVideoFrame forwards one encoded video frame when the active session
// implements VideoFrameSender. The bridge only forwards; capture/gating lives
// in the host/runtime uplink.
func (b *Bridge) SendVideoFrame(frame RealtimeVideoFrame) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	sender, ok := session.(VideoFrameSender)
	if !ok {
		return &Error{Code: "realtime/video_unavailable"}
	}
	if err := sender.SendVideoFrame(frame); err != nil {
		b.recordError("realtime/send_video_failed")
		return err
	}
	return nil
}

// SetVideoEnabled forwards an explicit video on/off control when the active
// session implements VideoStreamController.
func (b *Bridge) SetVideoEnabled(enabled bool) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	controller, ok := session.(VideoStreamController)
	if !ok {
		return &Error{Code: "realtime/video_unavailable"}
	}
	if err := controller.SetVideoEnabled(enabled); err != nil {
		b.recordError("realtime/video_state_failed")
		return err
	}
	return nil
}

// SendAudioFrame forwards one upstream audio frame when the active session
// implements AudioFrameSender. The bridge only forwards; capture/gating and
// the phase 6 host pipeline live outside the bridge.
func (b *Bridge) SendAudioFrame(frame RealtimeAudioFrame) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	sender, ok := session.(AudioFrameSender)
	if !ok {
		return &Error{Code: "realtime/audio_unavailable"}
	}
	if err := sender.SendAudioFrame(frame); err != nil {
		b.recordError("realtime/send_audio_failed")
		return err
	}
	return nil
}

// AudioChunks exposes downstream audio chunks when the active session
// implements AudioChunkSource; otherwise it returns nil. The bridge event loop
// does not consume this channel.
func (b *Bridge) AudioChunks() <-chan RealtimeAudioChunk {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return nil
	}
	source, ok := session.(AudioChunkSource)
	if !ok {
		return nil
	}
	return source.AudioChunks()
}

// AudioStops exposes playback stop notifications when the active session
// implements AudioStopSource; otherwise it returns nil.
func (b *Bridge) AudioStops() <-chan RealtimeAudioStop {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return nil
	}
	source, ok := session.(AudioStopSource)
	if !ok {
		return nil
	}
	return source.AudioStops()
}

// ReportPlaybackChunk forwards an actual playback acknowledgement.
func (b *Bridge) ReportPlaybackChunk(runID, turnID, chunkID string) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	reporter, ok := session.(AudioPlaybackReporter)
	if !ok {
		return &Error{Code: "realtime/audio_unavailable"}
	}
	if err := reporter.ReportPlaybackChunk(runID, turnID, chunkID); err != nil {
		b.recordError("realtime/playback_report_failed")
		return err
	}
	return nil
}

// ReportPlaybackCompleted forwards the reply-complete playback acknowledgement.
func (b *Bridge) ReportPlaybackCompleted(runID, turnID string) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	reporter, ok := session.(AudioPlaybackReporter)
	if !ok {
		return &Error{Code: "realtime/audio_unavailable"}
	}
	if err := reporter.ReportPlaybackCompleted(runID, turnID); err != nil {
		b.recordError("realtime/playback_report_failed")
		return err
	}
	return nil
}

// ReportPlaybackStopped forwards partial playback progress after a stop.
func (b *Bridge) ReportPlaybackStopped(runID, turnID string, playedAudioMs int) error {
	b.mu.Lock()
	session := b.session
	active := b.state == bridgeStateActive && !b.closing && !b.closed
	b.mu.Unlock()
	if !active || session == nil {
		return fmt.Errorf("%w: bridge is not active", ErrBridgeState)
	}
	reporter, ok := session.(AudioPlaybackReporter)
	if !ok {
		return &Error{Code: "realtime/audio_unavailable"}
	}
	if err := reporter.ReportPlaybackStopped(runID, turnID, playedAudioMs); err != nil {
		b.recordError("realtime/playback_report_failed")
		return err
	}
	return nil
}

// Close cancels the active background task, closes the provider session and
// waits for bridge goroutines. It is idempotent.
func (b *Bridge) Close(ctx context.Context, reason string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	if b.closing {
		b.mu.Unlock()
		select {
		case <-b.closedCh:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	b.closing = true
	b.state = bridgeStateClosing
	session := b.session
	cancel := b.runCancel
	operator := b.operator
	b.mu.Unlock()

	if operator != nil {
		cancelCtx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
		_ = operator.CancelTask(cancelCtx)
		cancelFn()
	}
	if session != nil {
		_ = session.Close(reason)
	}
	if cancel != nil {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		b.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		b.finishClosed()
		return ctx.Err()
	}
	b.finishClosed()
	return nil
}

func (b *Bridge) finishClosed() {
	b.mu.Lock()
	b.state = bridgeStateClosed
	b.closed = true
	b.closing = true
	b.activeTask = nil
	b.mu.Unlock()
	b.closeChOnce.Do(func() { close(b.closedCh) })
}

func (b *Bridge) eventLoop(ctx context.Context, session RealtimeSession) {
	defer b.wg.Done()
	events := session.Events()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				b.handleSessionClosed(ctx)
				return
			}
			b.handleEvent(ctx, session, ev)
			if b.onEvent != nil {
				b.onEvent(ev)
			}
			b.mu.Lock()
			closed := b.state == bridgeStateClosed
			b.mu.Unlock()
			if closed {
				return
			}
		}
	}
}

func (b *Bridge) handleEvent(ctx context.Context, session RealtimeSession, ev RealtimeEvent) {
	switch ev.Kind {
	case EventToolCall:
		b.enqueueToolCall(ev)
	case EventToolCancel:
		b.handleToolCancel(ctx, ev)
	case EventSessionClosed:
		b.handleSessionClosed(ctx)
	case EventError:
		b.recordError(sanitizeToken(ev.ErrorCode, 64, "realtime/error"))
	case EventUsage:
		if ev.Usage != nil {
			usage := *ev.Usage
			b.mu.Lock()
			b.lastUsage = &usage
			b.mu.Unlock()
		}
	}
}

func (b *Bridge) enqueueToolCall(ev RealtimeEvent) {
	callID := strings.TrimSpace(ev.CallID)
	if callID == "" {
		b.recordError("realtime/invalid_tool_call")
		return
	}
	name := strings.TrimSpace(ev.Name)
	if name == "" {
		b.recordError("realtime/invalid_tool_call")
		return
	}
	b.mu.Lock()
	if _, seen := b.seenCallIDs[callID]; seen {
		b.mu.Unlock()
		return
	}
	b.seenCallIDs[callID] = struct{}{}
	b.seenOrder = append(b.seenOrder, callID)
	if len(b.seenOrder) > MaxTrackedCallIDs {
		oldest := b.seenOrder[0]
		b.seenOrder = b.seenOrder[1:]
		delete(b.seenCallIDs, oldest)
	}
	b.toolCalls++
	ev.CallID = callID
	ev.Name = name
	b.mu.Unlock()

	select {
	case b.toolQueue <- ev:
	default:
		b.recordError("realtime/tool_queue_full")
	}
}

func (b *Bridge) handleToolCancel(ctx context.Context, ev RealtimeEvent) {
	callID := strings.TrimSpace(ev.CallID)
	if callID == "" {
		return
	}
	b.mu.Lock()
	task := b.activeTask
	operator := b.operator
	if task != nil && task.callID != callID {
		task = nil
	}
	if task != nil {
		b.activeTask = nil
	}
	b.mu.Unlock()
	if task == nil || operator == nil {
		return
	}
	cancelCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_ = operator.CancelTask(cancelCtx)
	cancel()
}

func (b *Bridge) toolWorker(ctx context.Context, session RealtimeSession) {
	defer b.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-b.toolQueue:
			b.executeToolCall(ctx, session, ev)
		}
	}
}

func (b *Bridge) resultLoop(ctx context.Context, results <-chan TaskResult) {
	defer b.wg.Done()
	if results == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case res, ok := <-results:
			if !ok {
				return
			}
			b.handleTaskResult(ctx, res)
		}
	}
}

func (b *Bridge) executeToolCall(ctx context.Context, session RealtimeSession, ev RealtimeEvent) {
	args := ev.Args
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	switch ev.Name {
	case ToolRunTask:
		var params struct {
			Objective string `json:"objective"`
		}
		if err := decodeStrictArgs(args, &params); err != nil {
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/invalid_arguments"})
			return
		}
		objective := strings.TrimSpace(params.Objective)
		if objective == "" || utf8.RuneCountInString(objective) > MaxObjectiveChars {
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/invalid_arguments"})
			return
		}
		b.mu.Lock()
		if b.activeTask != nil {
			active := *b.activeTask
			b.mu.Unlock()
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{TaskID: active.id, Status: TaskStatusAlreadyRun})
			return
		}
		operator := b.operator
		if operator == nil {
			b.mu.Unlock()
			b.recordError("realtime/operator_unavailable")
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/operator_unavailable"})
			return
		}
		b.taskSeq++
		task := &activeTask{
			id:     fmt.Sprintf("task-%d", b.taskSeq),
			status: TaskStatusAccepted,
			callID: ev.CallID,
		}
		b.activeTask = task
		taskID := task.id
		b.mu.Unlock()

		if err := operator.SubmitTask(ctx, objective); err != nil {
			b.clearActiveTask(taskID)
			b.recordError("realtime/task_submit_failed")
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{TaskID: taskID, Status: TaskStatusFailed, ErrorCode: "realtime/task_submit_failed"})
			return
		}
		b.mu.Lock()
		if b.activeTask != nil && b.activeTask.id == taskID && b.activeTask.status == TaskStatusAccepted {
			b.activeTask.status = TaskStatusRunning
		}
		b.mu.Unlock()
		b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{TaskID: taskID, Status: TaskStatusAccepted})

	case ToolGetStatus:
		var empty struct{}
		if err := decodeStrictArgs(args, &empty); err != nil {
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/invalid_arguments"})
			return
		}
		b.mu.Lock()
		task := b.activeTask
		operator := b.operator
		b.mu.Unlock()
		status := operator.Status()
		if status.State == "" {
			status.State = TaskStatusIdle
		}
		if status.TurnStatus == "" {
			status.TurnStatus = TaskStatusIdle
		}
		if task != nil {
			status.TaskID = task.id
		}
		toolStatus := TaskStatusIdle
		if task != nil {
			toolStatus = task.status
		} else if status.TurnStatus == TaskStatusRunning {
			toolStatus = TaskStatusRunning
		}
		b.sendToolResult(ctx, session, ev.CallID, toolStatusResult{
			TaskID:          status.TaskID,
			Status:          toolStatus,
			State:           sanitizeToken(status.State, 64, ""),
			TurnStatus:      sanitizeToken(status.TurnStatus, 64, ""),
			QueuedInputs:    status.QueuedInputs,
			AwaitingConsent: status.AwaitingConsent,
			HasActiveAction: status.HasActiveAction,
		})

	case ToolStop:
		var empty struct{}
		if err := decodeStrictArgs(args, &empty); err != nil {
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/invalid_arguments"})
			return
		}
		b.mu.Lock()
		operator := b.operator
		task := b.activeTask
		taskID := ""
		if task != nil {
			taskID = task.id
		}
		b.mu.Unlock()
		if operator == nil {
			b.recordError("realtime/operator_unavailable")
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/operator_unavailable"})
			return
		}
		if err := operator.CancelTask(ctx); err != nil {
			b.recordError("realtime/task_cancel_failed")
			b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{TaskID: taskID, Status: TaskStatusFailed, ErrorCode: "realtime/task_cancel_failed"})
			return
		}
		if taskID != "" {
			b.clearActiveTask(taskID)
		}
		b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{TaskID: taskID, Status: TaskStatusCancelled})

	default:
		b.recordError("realtime/unknown_tool")
		b.sendToolResult(ctx, session, ev.CallID, toolTaskResult{Status: TaskStatusFailed, ErrorCode: "realtime/unknown_tool"})
	}
}

type toolTaskResult struct {
	TaskID    string `json:"taskId,omitempty"`
	Status    string `json:"status"`
	ErrorCode string `json:"errorCode,omitempty"`
}

type toolStatusResult struct {
	TaskID          string `json:"taskId,omitempty"`
	Status          string `json:"status"`
	State           string `json:"state,omitempty"`
	TurnStatus      string `json:"turnStatus,omitempty"`
	QueuedInputs    int    `json:"queuedInputs,omitempty"`
	AwaitingConsent bool   `json:"awaitingConsent,omitempty"`
	HasActiveAction bool   `json:"hasActiveAction,omitempty"`
}

func (b *Bridge) sendToolResult(ctx context.Context, session RealtimeSession, callID string, payload any) {
	if session == nil || callID == "" {
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		b.recordError("realtime/tool_result_encode_failed")
		return
	}
	output := boundText(string(data), b.maxResultChars)
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	select {
	case <-ctx.Done():
		return
	default:
	}
	if err := session.SendToolResult(callID, RealtimeToolResult{CallID: callID, Output: output}); err != nil {
		b.recordError("realtime/tool_result_send_failed")
	}
}

func (b *Bridge) handleTaskResult(ctx context.Context, raw TaskResult) {
	b.mu.Lock()
	task := b.activeTask
	if task == nil {
		b.mu.Unlock()
		return
	}
	b.activeTask = nil
	b.completedTasks++
	session := b.session
	b.mu.Unlock()
	if session == nil {
		return
	}
	result := b.normalizeTaskResult(raw)
	if deliverer, ok := session.(TaskResultDeliverer); ok {
		b.sendMu.Lock()
		err := deliverer.DeliverTaskResult(task.id, result)
		b.sendMu.Unlock()
		if err != nil {
			b.recordError("realtime/task_result_delivery_failed")
		}
		return
	}
	body := result.FinalAnswer
	if body == "" {
		body = result.ErrorCode
		if result.ErrorMessage != "" {
			if body != "" {
				body += ": "
			}
			body += result.ErrorMessage
		}
	}
	text := boundText(fmt.Sprintf("[background task %s %s]\n%s", task.id, result.Status, body), b.maxResultChars)
	b.sendMu.Lock()
	err := session.SendUserText(text)
	b.sendMu.Unlock()
	if err != nil {
		b.recordError("realtime/task_result_delivery_failed")
	}
	_ = ctx
}

func (b *Bridge) normalizeTaskResult(raw TaskResult) TaskResult {
	status := strings.ToLower(strings.TrimSpace(raw.Status))
	switch status {
	case TaskStatusCompleted, TaskStatusFailed, TaskStatusCancelled, TaskStatusDenied:
	default:
		status = TaskStatusFailed
	}
	return TaskResult{
		Status:       status,
		FinalAnswer:  boundText(raw.FinalAnswer, b.maxResultChars),
		ErrorCode:    sanitizeToken(raw.ErrorCode, 64, ""),
		ErrorMessage: boundText(raw.ErrorMessage, 512),
	}
}

func (b *Bridge) clearActiveTask(taskID string) {
	b.mu.Lock()
	if b.activeTask != nil && b.activeTask.id == taskID {
		b.activeTask = nil
	}
	b.mu.Unlock()
}

func (b *Bridge) handleSessionClosed(ctx context.Context) {
	b.mu.Lock()
	operator := b.operator
	hadTask := b.activeTask != nil
	b.activeTask = nil
	cancel := b.runCancel
	b.mu.Unlock()
	if hadTask && operator != nil {
		cancelCtx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
		_ = operator.CancelTask(cancelCtx)
		cancelFn()
	}
	b.finishClosed()
	if cancel != nil {
		cancel()
	}
	_ = ctx
}

func (b *Bridge) recordError(code string) {
	code = sanitizeToken(code, 64, "realtime/error")
	b.mu.Lock()
	b.lastErrorCode = code
	b.mu.Unlock()
}

func normalizeCapabilities(in RealtimeCapabilities) RealtimeCapabilities {
	out := cloneCapabilities(in)
	switch out.Status {
	case StatusAvailable, StatusDegraded, StatusUnavailable:
	default:
		out.Status = StatusUnavailable
		if out.Reason == "" {
			out.Reason = "invalid_capabilities"
		}
	}
	return out
}

func cloneCapabilities(in RealtimeCapabilities) RealtimeCapabilities {
	out := in
	out.VideoCodecs = append([]string(nil), in.VideoCodecs...)
	out.Limitations = append([]string(nil), in.Limitations...)
	return out
}

func decodeStrictArgs(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing arguments")
	}
	return nil
}

func boundText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 {
			return r
		}
		return ' '
	}, s)
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

func sanitizeToken(s string, max int, fallback string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var out strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-', r == '/', r == '.':
			out.WriteRune(r)
		}
	}
	result := out.String()
	if result == "" {
		return fallback
	}
	runes := []rune(result)
	if len(runes) > max {
		result = string(runes[:max])
	}
	return result
}
