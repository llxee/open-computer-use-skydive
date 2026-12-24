// Package agentbackend implements the trusted, local, model-agnostic minimal
// agent backend for the skydive computer-use runtime.
//
// The package is pure Go and cross-platform. It never calls PowerShell, the
// native helper, OS input or a real model provider by itself: a host/runtime
// adapter implements RuntimeAdapter and a model adapter implements
// ModelProvider. The backend owns the turn loop, preemption/cancellation
// semantics, consent waiting (never auto-approval), write-action non-retry
// rules, bounded context and sanitized status snapshots/events.
package agentbackend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultMaxSteps is 0 (unlimited). Long multi-step tasks may need many
	// observe/action/finish iterations; callers can still set a positive
	// MaxSteps cap explicitly.
	DefaultMaxSteps              = 0
	DefaultMaxRepeatedActions    = 12
	DefaultMaxQueuedInputs       = 8
	DefaultMaxImagesPerRequest   = 16
	DefaultMaxContextItems       = 512
	DefaultMaxObservationHistory = 24
	DefaultMaxErrorChars         = 240
	// MaxObservationSummaryRunes bounds a model-generated screenshot summary
	// stored on an observation and its history clone.
	MaxObservationSummaryRunes = 600
	DefaultActionCancelTimeout = 2 * time.Second
	DefaultShutdownTimeout     = 2 * time.Second
	// Long tasks accumulate observation/action/typed text across many steps;
	// keep enough redaction entries for a full long-running turn.
	maxSensitiveValues = 1024
	// Historical observation images are retained in bounded context history.
	// Bound their total payload so long turns cannot grow memory without limit.
	maxObservationHistoryImageBytes = 24 << 20
	observationHistoryTextRunes     = 4096
)

// Action batch limits. A batch is an ordered list of existing single actions
// executed sequentially within one provider step; each step keeps the normal
// per-action validation, consent, cancel and unknown-delivery semantics.
const (
	MaxBatchSteps     = 8
	MaxBatchTextBytes = 16384
	MaxBatchWaitMs    = 60000
	MaxBatchTimeoutMs = 120000
)

// Bounded read-only retry limits. Only transient Observe and image-pull
// failures are retried; actions, consent and overlay are never retried.
const (
	readRetryMaxAttempts  = 3
	readRetryInitialDelay = 100 * time.Millisecond
	readRetryMaxDelay     = 200 * time.Millisecond
)

// temporaryError is implemented by errors that explicitly report a transient
// condition safe for a bounded read-only retry.
type temporaryError interface {
	Temporary() bool
}

// AgentBackend is the minimal public contract of the local agent backend.
type AgentBackend interface {
	// SubmitInput accepts a user request. Under TurnPolicyInterrupt an active
	// turn is superseded immediately; under TurnPolicyQueue the input waits for
	// the active turn's safe boundary.
	SubmitInput(ctx context.Context, input string) error
	// Cancel cancels the active turn and drops queued inputs. It is idempotent.
	Cancel(ctx context.Context) error
	// Status returns a thread-safe snapshot safe for status surfaces.
	Status() StatusSnapshot
	// Subscribe returns a non-blocking latest-event channel and an unsubscribe
	// function. The channel is closed on unsubscribe or backend close.
	Subscribe() (<-chan StatusEvent, func())
	// Close cancels active work, cleans up runtime subscriptions and waits for
	// the backend loop to stop.
	Close(ctx context.Context) error
}

// Options configures a Backend.
type Options struct {
	Model    ModelConfig
	Provider ModelProvider
	Adapter  RuntimeAdapter

	TurnPolicy TurnPolicy

	MaxSteps              int
	MaxRepeatedActions    int
	MaxQueuedInputs       int
	MaxImagesPerRequest   int
	MaxContextItems       int
	MaxObservationHistory int
	MaxErrorChars         int

	// FramePush controls automatic half-duplex per-step screen frame pushes.
	// The zero value preserves latest-frame push behavior.
	FramePush   FramePushPolicy
	NativeInput bool // use automatic frame input guards instead of Observe

	SystemPrompt string
	EventOptions EventOptions
	Getenv       func(string) (string, bool)

	// DisableThinkingSummary turns off the optional provider-supplied
	// "思维缩略" excerpt. The phase still reports "thinking" with no summary.
	DisableThinkingSummary bool

	// DisableSafetyGuards is the explicit opt-out master switch. When true the
	// backend skips action loop guards (MaxRepeatedActions, failed-action
	// streaks, repeated desktop clicks, mixed-progress fatal checks and
	// tool-error streaks). Functional validation, cancellation and action
	// delivery semantics are still enforced. Default false.
	DisableSafetyGuards bool

	// OnTurnResult receives trusted-side turn results (including final answers).
	// It must not block.
	OnTurnResult func(TurnResult)

	// OnAction receives sanitized action lifecycle events ("started" before
	// SubmitAction and "finished" after the result resolves) for diagnostics.
	// It must not block and never receives typed text, raw key characters or
	// observation content.
	OnAction func(ActionEvent)

	// ActionCancelTimeout bounds best-effort adapter.CancelAction calls.
	ActionCancelTimeout time.Duration
}

// Backend is the concrete AgentBackend implementation.
type Backend struct {
	opts      Options
	runCtx    context.Context
	cancelRun context.CancelFunc

	configured      bool
	depsUnavailable bool
	credential      Secret
	secretValues    []string
	displayName     string
	events          *eventBroker

	inputCh    chan inputCommand
	cancelCh   chan chan error
	closeReqCh chan context.Context
	closeOnce  sync.Once
	doneCh     chan struct{}
	turnDoneCh chan turnOutcome

	// Actor-owned fields (only the run goroutine mutates them).
	active     *activeTurn
	queue      []string
	nextTurnID uint64
	nextToken  uint64

	// statusMu protects status, activeToken and llmSeq.
	statusMu    sync.Mutex
	status      StatusSnapshot
	activeToken uint64
	llmSeq      uint64

	// Runtime event subscription and per-action waiters.
	waitersMu            sync.Mutex
	waiters              map[string]chan RuntimeEvent
	consentWaiters       map[string]string
	runtimeEventsStarted bool
	runtimeEventsErr     *AgentError
	runtimeEventsClosed  bool
	pumpDone             chan struct{}
	eventsCh             <-chan RuntimeEvent

	turnWG   sync.WaitGroup
	cancelWG sync.WaitGroup

	// batchTimeoutOverride overrides MaxBatchTimeoutMs for one backend; tests
	// set it to exercise the batch wall-clock stop at a step boundary.
	batchTimeoutOverride time.Duration
}

var _ AgentBackend = (*Backend)(nil)

type inputCommand struct {
	text string
	ack  chan error
}

type stopReason int

const (
	stopReasonNone stopReason = iota
	stopReasonUserCancel
	stopReasonInterrupt
	stopReasonClose
)

type activeTurn struct {
	id     uint64
	token  uint64
	ctx    context.Context
	cancel context.CancelFunc

	mu             sync.Mutex
	stopped        atomic.Bool
	reason         stopReason
	activeActionID string
	resultOnce     sync.Once

	metricsMu sync.Mutex
	metrics   *TurnMetrics
}

func (t *activeTurn) isStopped() bool { return t.stopped.Load() }

// stop transitions the turn to stopped and returns the in-flight action ID
// exactly once, so adapter CancelAction is requested at most once per turn.
func (t *activeTurn) stop(reason stopReason) string {
	t.mu.Lock()
	if t.stopped.Load() {
		t.mu.Unlock()
		return ""
	}
	t.reason = reason
	actionID := t.activeActionID
	t.activeActionID = ""
	t.stopped.Store(true)
	t.mu.Unlock()
	t.cancel()
	return actionID
}

func (t *activeTurn) stopReason() stopReason {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.stopped.Load() {
		return stopReasonNone
	}
	return t.reason
}

func (t *activeTurn) beginAction(actionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped.Load() || t.ctx.Err() != nil {
		return false
	}
	t.activeActionID = actionID
	return true
}

func (t *activeTurn) endAction(actionID string) {
	t.mu.Lock()
	if t.activeActionID == actionID {
		t.activeActionID = ""
	}
	t.mu.Unlock()
}

func (t *activeTurn) setMetrics(m *TurnMetrics) {
	t.metricsMu.Lock()
	t.metrics = cloneTurnMetrics(m)
	t.metricsMu.Unlock()
}

func (t *activeTurn) metricsSnapshot() *TurnMetrics {
	t.metricsMu.Lock()
	defer t.metricsMu.Unlock()
	return cloneTurnMetrics(t.metrics)
}

type turnOutcomeKind int

const (
	turnOutcomeCompleted turnOutcomeKind = iota
	turnOutcomeFailed
	turnOutcomeCancelled
)

type turnOutcome struct {
	token       uint64
	turnID      uint64
	kind        turnOutcomeKind
	turnStatus  TurnStatus
	finalAnswer string
	err         *AgentError
}

type turnFailure struct {
	code    ErrorCode
	message string
}

// New creates and starts a Backend. A missing/incomplete model config yields an
// honest unconfigured state rather than failing construction; missing provider
// or adapter yields an unavailable state.
func New(ctx context.Context, opts Options) (*Backend, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.TurnPolicy == "" {
		opts.TurnPolicy = TurnPolicyInterrupt
	}
	if opts.TurnPolicy != TurnPolicyInterrupt && opts.TurnPolicy != TurnPolicyQueue {
		return nil, fmt.Errorf("%w: unsupported turn policy %q", ErrInvalidOptions, opts.TurnPolicy)
	}
	if opts.MaxSteps < 0 {
		opts.MaxSteps = 0
	}
	if opts.MaxRepeatedActions == 0 {
		opts.MaxRepeatedActions = DefaultMaxRepeatedActions
	}
	if opts.MaxQueuedInputs <= 0 {
		opts.MaxQueuedInputs = DefaultMaxQueuedInputs
	}
	if opts.MaxImagesPerRequest <= 0 {
		opts.MaxImagesPerRequest = DefaultMaxImagesPerRequest
	}
	if opts.MaxContextItems <= 0 {
		opts.MaxContextItems = DefaultMaxContextItems
	}
	if opts.MaxObservationHistory <= 0 {
		opts.MaxObservationHistory = DefaultMaxObservationHistory
	}
	if opts.MaxErrorChars <= 0 {
		opts.MaxErrorChars = DefaultMaxErrorChars
	}
	if opts.ActionCancelTimeout <= 0 {
		opts.ActionCancelTimeout = DefaultActionCancelTimeout
	}
	if opts.Getenv == nil {
		opts.Getenv = os.LookupEnv
	}
	framePush, err := NormalizeFramePushPolicy(opts.FramePush)
	if err != nil {
		return nil, err
	}
	opts.FramePush = framePush
	if opts.NativeInput {
		if _, ok := opts.Adapter.(ImageResultRuntime); !ok || framePush.Mode == FramePushOff {
			return nil, fmt.Errorf("native input requires automatic frames with input guards")
		}
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	b := &Backend{
		opts:            opts,
		runCtx:          runCtx,
		cancelRun:       cancelRun,
		configured:      opts.Model.IsConfigured(),
		depsUnavailable: opts.Provider == nil || opts.Adapter == nil,
		inputCh:         make(chan inputCommand),
		cancelCh:        make(chan chan error),
		closeReqCh:      make(chan context.Context, 1),
		doneCh:          make(chan struct{}),
		turnDoneCh:      make(chan turnOutcome, 16),
		waiters:         make(map[string]chan RuntimeEvent),
		consentWaiters:  make(map[string]string),
	}

	if b.configured {
		if cred, err := opts.Model.ResolveCredential(opts.Getenv); err == nil && !cred.IsEmpty() {
			b.credential = cred
			b.secretValues = append(b.secretValues, cred.Reveal())
		}
	}
	display := opts.Model.EffectiveDisplayName()
	if display != "" {
		b.displayName = RedactAndBound(display, 80, b.secretValues...)
	}

	initialState := StateIdle
	switch {
	case !b.configured:
		initialState = StateUnconfigured
	case b.depsUnavailable:
		initialState = StateUnavailable
	}
	now := statusNow()
	b.status = StatusSnapshot{
		Version:          StatusSchemaVersion,
		Revision:         1,
		State:            initialState,
		ModelDisplayName: b.displayName,
		TurnStatus:       TurnStatusIdle,
		TurnPolicy:       opts.TurnPolicy,
		UpdatedAt:        now,
	}

	interval := opts.EventOptions.Interval
	if opts.EventOptions.DisableCoalescing {
		interval = 0
	} else if interval <= 0 {
		interval = DefaultStatusEventInterval
	}
	b.events = newEventBroker(interval, opts.EventOptions.SubscriberBuffer, opts.EventOptions.Callback)

	go b.run()
	return b, nil
}

// SubmitInput implements AgentBackend.
func (b *Backend) SubmitInput(ctx context.Context, input string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(input) == "" {
		return newAgentError(CodeInvalidInput, "input must not be empty")
	}
	cmd := inputCommand{text: input, ack: make(chan error, 1)}
	select {
	case b.inputCh <- cmd:
	case <-ctx.Done():
		return ctx.Err()
	case <-b.doneCh:
		return newAgentError(CodeClosed, "agent backend is closed")
	}
	select {
	case err := <-cmd.ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-b.doneCh:
		select {
		case err := <-cmd.ack:
			return err
		default:
			return newAgentError(CodeClosed, "agent backend is closed")
		}
	}
}

// Cancel implements AgentBackend. It is idempotent.
func (b *Backend) Cancel(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan error, 1)
	select {
	case b.cancelCh <- ack:
	case <-ctx.Done():
		return ctx.Err()
	case <-b.doneCh:
		return nil
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-b.doneCh:
		select {
		case err := <-ack:
			return err
		default:
			return nil
		}
	}
}

// Status implements AgentBackend.
func (b *Backend) Status() StatusSnapshot {
	b.statusMu.Lock()
	defer b.statusMu.Unlock()
	return cloneStatusSnapshot(b.status)
}

// Subscribe implements AgentBackend.
func (b *Backend) Subscribe() (<-chan StatusEvent, func()) {
	return b.events.subscribe()
}

// Close implements AgentBackend.
func (b *Backend) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-b.doneCh:
		return nil
	default:
	}
	b.closeOnce.Do(func() {
		select {
		case b.closeReqCh <- ctx:
		default:
		}
	})
	select {
	case <-b.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Backend) run() {
	defer close(b.doneCh)
	for {
		select {
		case <-b.runCtx.Done():
			b.shutdown(context.Background())
			return
		case closeCtx := <-b.closeReqCh:
			b.shutdown(closeCtx)
			return
		case cmd := <-b.inputCh:
			b.handleInput(cmd)
		case ack := <-b.cancelCh:
			b.handleCancel()
			ack <- nil
		case out := <-b.turnDoneCh:
			b.handleTurnDone(out)
		}
	}
}

func (b *Backend) shutdown(closeCtx context.Context) {
	b.cancelRun()

	if b.active != nil {
		turn := b.active
		b.active = nil
		actionID := turn.stop(stopReasonClose)
		if actionID != "" {
			b.requestCancelAction(actionID, "backend_closed")
		}
		b.statusMu.Lock()
		b.activeToken = 0
		s := &b.status
		s.State = StatePaused
		s.TurnStatus = TurnStatusCancelled
		s.Notice = NoticeClosed
		s.QueuedInputs = 0
		s.LastError = nil
		s.LLM = nil
		s.Usage.TurnsCancelled++
		s.Revision++
		s.UpdatedAt = statusNow()
		snap := cloneStatusSnapshot(*s)
		b.events.publish(StatusEvent{
			Version:  StatusSchemaVersion,
			Kind:     EventTurnCancelled,
			Notice:   NoticeClosed,
			Snapshot: snap,
			At:       snap.UpdatedAt,
		})
		b.statusMu.Unlock()
		b.emitTurnResult(turn, TurnResult{TurnID: turn.id, Status: TurnStatusCancelled, Error: newAgentError(CodeCancelled, "agent backend closed")})
	}
	b.queue = nil

	// Wait for near in-flight turns and best-effort cancellation goroutines for
	// a bounded time/context before closing the event broker and reporting
	// Close complete.
	waitCtx, cancelWait := boundedShutdownContext(closeCtx)
	defer cancelWait()

	b.waitersMu.Lock()
	pumpDone := b.pumpDone
	b.waitersMu.Unlock()

	waitGroupWithContext(waitCtx, &b.turnWG)
	waitGroupWithContext(waitCtx, &b.cancelWG)
	if pumpDone != nil {
		select {
		case <-pumpDone:
		case <-waitCtx.Done():
		}
	}
	b.events.close()
}

func boundedShutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(DefaultShutdownTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	return context.WithDeadline(ctx, deadline)
}

func waitGroupWithContext(ctx context.Context, wg *sync.WaitGroup) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (b *Backend) handleInput(cmd inputCommand) {
	if !b.configured {
		err := newAgentError(CodeUnconfigured, "model provider is not configured")
		b.setRejectedStatusError(err)
		cmd.ack <- err
		return
	}
	if b.depsUnavailable {
		err := newAgentError(CodeUnavailable, "model provider or runtime adapter is unavailable")
		b.setRejectedStatusError(err)
		cmd.ack <- err
		return
	}
	if strings.TrimSpace(cmd.text) == "" {
		cmd.ack <- newAgentError(CodeInvalidInput, "input must not be empty")
		return
	}

	if b.active == nil {
		b.ensureRuntimeEvents()
		b.startTurn(cmd.text, NoticeNone)
		cmd.ack <- nil
		return
	}

	switch b.opts.TurnPolicy {
	case TurnPolicyInterrupt:
		old := b.active
		b.active = nil
		actionID := old.stop(stopReasonInterrupt)
		if actionID != "" {
			b.requestCancelAction(actionID, "turn_interrupted")
		}
		b.queue = nil

		b.statusMu.Lock()
		b.activeToken = 0
		s := &b.status
		s.TurnStatus = TurnStatusSuperseded
		s.Notice = NoticeNewInputInterrupt
		s.QueuedInputs = 0
		s.LLM = nil
		s.Usage.TurnsSuperseded++
		s.Revision++
		s.UpdatedAt = statusNow()
		snap := cloneStatusSnapshot(*s)
		b.events.publish(StatusEvent{
			Version:  StatusSchemaVersion,
			Kind:     EventTurnPreempted,
			Notice:   NoticeNewInputInterrupt,
			Snapshot: snap,
			At:       snap.UpdatedAt,
		})
		b.statusMu.Unlock()
		b.emitTurnResult(old, TurnResult{TurnID: old.id, Status: TurnStatusSuperseded})

		b.ensureRuntimeEvents()
		b.startTurn(cmd.text, NoticeNewInputInterrupt)
		cmd.ack <- nil

	case TurnPolicyQueue:
		if len(b.queue) >= b.opts.MaxQueuedInputs {
			cmd.ack <- newAgentError(CodeQueueFull, "input queue is full")
			return
		}
		b.queue = append(b.queue, cmd.text)
		b.statusMu.Lock()
		s := &b.status
		s.Notice = NoticeNewInputQueued
		s.QueuedInputs = len(b.queue)
		s.Revision++
		s.UpdatedAt = statusNow()
		snap := cloneStatusSnapshot(*s)
		b.events.publish(StatusEvent{
			Version:  StatusSchemaVersion,
			Kind:     EventTurnQueued,
			Notice:   NoticeNewInputQueued,
			Snapshot: snap,
			At:       snap.UpdatedAt,
		})
		b.statusMu.Unlock()
		cmd.ack <- nil
	}
}

func (b *Backend) setRejectedStatusError(err *AgentError) {
	b.statusMu.Lock()
	defer b.statusMu.Unlock()
	s := &b.status
	s.LastError = statusErrorFromAgent(err)
	s.Revision++
	s.UpdatedAt = statusNow()
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     EventError,
		Snapshot: snap,
		At:       snap.UpdatedAt,
	})
}

func (b *Backend) startTurn(input string, notice TurnNotice) {
	b.nextTurnID++
	b.nextToken++
	turnID := b.nextTurnID
	token := b.nextToken
	turnCtx, cancel := context.WithCancel(b.runCtx)
	turn := &activeTurn{id: turnID, token: token, ctx: turnCtx, cancel: cancel}
	b.active = turn

	b.statusMu.Lock()
	b.activeToken = token
	s := &b.status
	s.State = StateThinking
	s.TurnID = turnID
	s.TurnStatus = TurnStatusRunning
	s.Notice = notice
	s.QueuedInputs = len(b.queue)
	s.LastError = nil
	s.LLM = nil
	s.Usage.TurnsStarted++
	s.Revision++
	s.UpdatedAt = statusNow()
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     EventTurnStarted,
		Notice:   notice,
		Snapshot: snap,
		At:       snap.UpdatedAt,
	})
	b.statusMu.Unlock()

	b.turnWG.Add(1)
	go func() {
		defer b.turnWG.Done()
		out := b.executeTurn(turn, input)
		select {
		case b.turnDoneCh <- out:
		case <-b.runCtx.Done():
		}
	}()
}

func (b *Backend) handleCancel() {
	if b.active == nil {
		if len(b.queue) > 0 {
			b.queue = nil
			b.statusMu.Lock()
			s := &b.status
			s.QueuedInputs = 0
			s.Revision++
			s.UpdatedAt = statusNow()
			snap := cloneStatusSnapshot(*s)
			b.events.publish(StatusEvent{
				Version:  StatusSchemaVersion,
				Kind:     EventSnapshot,
				Snapshot: snap,
				At:       snap.UpdatedAt,
			})
			b.statusMu.Unlock()
		}
		return
	}

	turn := b.active
	b.active = nil
	actionID := turn.stop(stopReasonUserCancel)
	if actionID != "" {
		b.requestCancelAction(actionID, "user_cancel")
	}
	b.queue = nil

	b.statusMu.Lock()
	b.activeToken = 0
	s := &b.status
	s.State = StatePaused
	s.TurnStatus = TurnStatusCancelled
	s.Notice = NoticeCancelled
	s.QueuedInputs = 0
	s.LastError = nil
	s.LLM = nil
	s.Usage.TurnsCancelled++
	s.Revision++
	s.UpdatedAt = statusNow()
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     EventTurnCancelled,
		Notice:   NoticeCancelled,
		Snapshot: snap,
		At:       snap.UpdatedAt,
	})
	b.statusMu.Unlock()
	b.emitTurnResult(turn, TurnResult{TurnID: turn.id, Status: TurnStatusCancelled})
}

func (b *Backend) handleTurnDone(out turnOutcome) {
	if b.active == nil || b.active.token != out.token {
		// Stale outcome from a cancelled/superseded turn; its result was already
		// emitted or suppressed and it must not affect current status.
		return
	}
	turn := b.active
	b.active = nil

	b.statusMu.Lock()
	b.activeToken = 0
	s := &b.status
	s.QueuedInputs = len(b.queue)
	s.LLM = nil
	var eventKind StatusEventKind
	var eventNotice TurnNotice
	switch out.kind {
	case turnOutcomeCompleted:
		s.State = StateDone
		s.TurnStatus = TurnStatusCompleted
		s.Notice = NoticeNone
		s.LastError = nil
		s.Usage.TurnsCompleted++
		eventKind = EventTurnCompleted
		eventNotice = NoticeNone
	case turnOutcomeFailed:
		s.State = StateError
		s.TurnStatus = TurnStatusFailed
		s.Notice = NoticeNone
		s.LastError = statusErrorFromAgent(out.err)
		s.Usage.TurnsFailed++
		eventKind = EventTurnFailed
		eventNotice = NoticeNone
	default:
		status := out.turnStatus
		if status == "" {
			status = TurnStatusCancelled
		}
		s.State = StatePaused
		s.TurnStatus = status
		s.Notice = NoticeCancelled
		s.Usage.TurnsCancelled++
		eventKind = EventTurnCancelled
		eventNotice = NoticeCancelled
	}
	s.Revision++
	s.UpdatedAt = statusNow()
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     eventKind,
		Notice:   eventNotice,
		Snapshot: snap,
		At:       snap.UpdatedAt,
	})
	b.statusMu.Unlock()

	switch out.kind {
	case turnOutcomeCompleted:
		b.emitTurnResult(turn, TurnResult{TurnID: turn.id, Status: TurnStatusCompleted, FinalAnswer: out.finalAnswer})
	case turnOutcomeFailed:
		b.emitTurnResult(turn, TurnResult{TurnID: turn.id, Status: TurnStatusFailed, Error: out.err})
	default:
		status := out.turnStatus
		if status == "" {
			status = TurnStatusCancelled
		}
		b.emitTurnResult(turn, TurnResult{TurnID: turn.id, Status: status})
	}

	if len(b.queue) > 0 && b.opts.TurnPolicy == TurnPolicyQueue {
		next := b.queue[0]
		b.queue = b.queue[1:]
		b.startTurn(next, NoticeQueuedInputStarted)
	}
}

func (b *Backend) emitTurnResult(turn *activeTurn, result TurnResult) {
	if b.opts.OnTurnResult == nil {
		return
	}
	turn.resultOnce.Do(func() {
		if result.Metrics == nil {
			result.Metrics = turn.metricsSnapshot()
		}
		func() {
			defer func() { _ = recover() }()
			b.opts.OnTurnResult(result)
		}()
	})
}

const (
	maxFailedActionAttempts         = 2
	repeatedFailedActionLoopMessage = "identical action failed twice with delivery not_started; not repeating it unchanged; choose a changed or alternate action or finish honestly"
)

func recordFailedActionOutcome(failed map[string]int, fingerprint string, result ActionResult) {
	if result.Status == ActionStatusFailed && result.Delivery == DeliveryNotStarted {
		failed[fingerprint]++
		return
	}
	if actionDispatchedResult(result) {
		// A changed or delivered action may have altered the UI/focus state.
		for key := range failed {
			delete(failed, key)
		}
	}
}

func (b *Backend) executeTurn(turn *activeTurn, input string) turnOutcome {
	turnStart := time.Now()
	metrics := &TurnMetrics{}
	freshness := newObservationWatermark()
	defer func() {
		metrics.TurnDurationMs = roundMillis(durationMillis(time.Since(turnStart)))
		freshness.reportMetrics(metrics)
		turn.setMetrics(metrics)
	}()
	sensitive := addSensitive(nil, input)
	var history []ContextItem
	var latestObs *Observation
	steps := 0
	overlayCount := 0
	contextReady := false
	lastFingerprint := ""
	repeatCount := 0
	// failedActionAttempts counts consecutive failed/not_started attempts for an
	// unchanged action fingerprint. A stale target may resolve after a fresh
	// observation, so one retry is allowed; a changed/dispatched action clears
	// the counters, and an unchanged third attempt is blocked. Write actions
	// with unknown/partial delivery fail immediately in submitAndResolveAction
	// and never reach this map.
	failedActionAttempts := make(map[string]int)
	toolErrorStreak := 0
	var desktopClicks desktopClickGuard
	var mixedProgress mixedProgressGuard
	var selectedWindowID int64
	var pendingObserveWindowRefresh bool
	var currentPush *ContextItem
	metrics.FramePushMode = string(b.opts.FramePush.Mode)

	for {
		if b.turnStopped(turn) {
			return b.cancelledOutcome(turn)
		}
		if b.opts.MaxSteps > 0 && steps >= b.opts.MaxSteps {
			return b.failedOutcome(turn, b.failure(CodeMaxSteps, fmt.Sprintf("maximum steps (%d) exceeded", b.opts.MaxSteps), sensitive))
		}

		stepPushedFrames := 0
		var stepPushedBytes int64
		if !contextReady {
			if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.State = StateRequestingImages; s.LLM = nil }) {
				return b.cancelledOutcome(turn)
			}
			observeStart := time.Now()
			observeReq := ObserveRequest{IncludeImage: false}
			if selectedWindowID > 0 {
				observeReq.Scope = "window"
				observeReq.WindowID = selectedWindowID
			}
			var obs Observation
			var err error
			if !b.opts.NativeInput {
				obs, err = retryReadOnly(b, turn, &metrics.ObserveRetries, turn.ctx, func() (Observation, error) {
					return b.opts.Adapter.Observe(turn.ctx, observeReq)
				})
				recordLatency(&metrics.Observations, &metrics.ObservationTotalMs, &metrics.ObservationMaxMs, time.Since(observeStart))
			}
			if err != nil {
				if b.turnStopped(turn) {
					return b.cancelledOutcome(turn)
				}
				return b.failedOutcome(turn, b.failure(CodeObservationFailed, "observe failed: "+err.Error(), sensitive))
			}
			if selectedWindowID > 0 && (obs.Scope != "window" || obs.WindowID != selectedWindowID) {
				return b.failedOutcome(turn, b.failure(CodeObservationFailed, fmt.Sprintf("window observation mismatch: requested windowId=%d scope=window, got windowId=%d scope=%s", selectedWindowID, obs.WindowID, obs.Scope), sensitive))
			}
			wasObserveRefresh := pendingObserveWindowRefresh
			pendingObserveWindowRefresh = false
			refreshChanged := false
			if wasObserveRefresh {
				refreshChanged = windowObservationChanged(latestObs, &obs)
			}
			pushedItem, pushStats, pushErr, cancelled := b.pushContextFrames(turn, metrics, &obs)
			if cancelled {
				return b.cancelledOutcome(turn)
			}
			if pushErr != nil {
				if b.turnStopped(turn) {
					return b.cancelledOutcome(turn)
				}
				return b.failedOutcome(turn, b.failure(CodeImageRequestFailed, "image request failed: "+pushErr.Error(), sensitive))
			}
			freshness.stampObservation(&obs)
			if pushedItem != nil {
				freshness.stampContextImages(pushedItem, obs.Stale)
			}
			sensitive = addSensitive(sensitive, obs.Text)
			history = b.sealObservationHistory(history, latestObs, currentPush)
			history = clearContextImagesHistory(history)
			history = appendObservationContextItem(history, ContextItem{Kind: ContextObservation, Observation: &obs}, b.opts.MaxContextItems)
			obsRef := obs
			latestObs = &obsRef
			currentPush = pushedItem
			stepPushedFrames = pushStats.frames
			stepPushedBytes = pushStats.bytes
			contextReady = true
			if wasObserveRefresh {
				decision := mixedDecisionNoProgress
				if refreshChanged {
					decision = mixedDecisionUseful
				}
				if !b.opts.DisableSafetyGuards && mixedProgress.track(decision, &history, b.opts.MaxContextItems) {
					return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
				}
			}
		}

		steps++
		if !b.addTurnUsage(turn, func(u *Usage) { u.ProviderSteps++ }) {
			return b.cancelledOutcome(turn)
		}
		now := statusNow()
		if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) {
			s.State = StateThinking
			b.setLLMStatusLocked(s, turn.id, steps, PhaseWaitingFT, "", now)
		}) {
			return b.cancelledOutcome(turn)
		}
		secrets := make([]string, 0, len(b.secretValues)+len(sensitive))
		secrets = append(secrets, b.secretValues...)
		secrets = append(secrets, sensitive...)
		redactor := NewRedactor(secrets...)
		requestContext := make([]ContextItem, 0, len(history)+1)
		requestContext = append(requestContext, history...)
		if currentPush != nil {
			requestContext = append(requestContext, *currentPush)
		}
		req := ProviderRequest{
			TurnID:       turn.id,
			Input:        input,
			Instructions: b.opts.SystemPrompt,
			Model:        b.opts.Model.Model,
			Endpoint:     b.opts.Model.Endpoint,
			Credential:   b.credential,
			Context:      requestContext,
			OnPhase: func(ev PhaseEvent) {
				b.applyProviderPhase(turn, steps, ev, redactor)
			},
		}
		generateStart := time.Now()
		decision, perr := b.opts.Provider.Generate(turn.ctx, req)
		generateMs := roundMillis(durationMillis(time.Since(generateStart)))
		if b.turnStopped(turn) {
			// Late provider response after cancel/preempt must be discarded.
			return b.cancelledOutcome(turn)
		}
		if perr != nil {
			metrics.ProviderSteps = append(metrics.ProviderSteps, ProviderStepMetrics{
				Step:         steps,
				Kind:         "error",
				TotalMs:      generateMs,
				PushedFrames: stepPushedFrames,
				PushedBytes:  stepPushedBytes,
			})
			return b.failedOutcome(turn, b.failure(CodeProviderError, "model provider failed: "+perr.Error(), sensitive))
		}
		rawSummary := strings.TrimSpace(decision.ScreenSummary)
		if rawSummary == "" && latestObs != nil {
			// Keep a concise metadata fallback for steps where the model omitted
			// its screenshot summary; real model summaries remain preferred.
			rawSummary = fallbackObservationSummary(latestObs)
		}
		if rawSummary != "" {
			cleaned := redactor.RedactAndBound(rawSummary, MaxObservationSummaryRunes)
			if cleaned != "" {
				applyObservationSummary(history, latestObs, cleaned)
				sensitive = addSensitive(sensitive, cleaned)
			}
		}
		stepMetric := ProviderStepMetrics{
			Step:         steps,
			TotalMs:      generateMs,
			PushedFrames: stepPushedFrames,
			PushedBytes:  stepPushedBytes,
		}
		if decision.Timing != nil {
			stepMetric.HeadersMs = decision.Timing.HeadersMs
			stepMetric.TTFTMs = decision.Timing.TTFTMs
			stepMetric.FirstContentMs = decision.Timing.FirstContentMs
			stepMetric.Streamed = decision.Timing.Streamed
		}
		if decision.Usage != nil {
			inTok := decision.Usage.InputTokens
			outTok := decision.Usage.OutputTokens
			if inTok < 0 {
				inTok = 0
			}
			if outTok < 0 {
				outTok = 0
			}
			stepMetric.InputTokens = inTok
			stepMetric.OutputTokens = outTok
			b.addTurnUsage(turn, func(u *Usage) {
				u.InputTokens += uint64(inTok)
				u.OutputTokens += uint64(outTok)
			})
		}
		switch {
		case decision.FinalAnswer != "":
			stepMetric.Kind = "finish"
		case decision.RequestImages != nil:
			stepMetric.Kind = "request_images"
		case decision.ObserveWindow != nil:
			stepMetric.Kind = "observe_window"
		case decision.Overlay != nil:
			stepMetric.Kind = "overlay"
		case decision.ToolError != nil:
			stepMetric.Kind = "tool_error"
		case decision.Action != nil:
			stepMetric.Kind = "action"
		case len(decision.Actions) > 0:
			stepMetric.Kind = "batch_actions"
		default:
			stepMetric.Kind = "invalid"
		}
		metrics.ProviderSteps = append(metrics.ProviderSteps, stepMetric)

		hasAction := decision.Action != nil
		hasActions := len(decision.Actions) > 0
		hasFinal := decision.FinalAnswer != ""
		hasImages := decision.RequestImages != nil
		hasObserveWindow := decision.ObserveWindow != nil
		if b.opts.NativeInput && (hasImages || hasObserveWindow) {
			return b.failedOutcome(turn, b.failure(CodeInvalidResponse, "Native input allows automatic frames only", sensitive))
		}
		hasOverlay := decision.Overlay != nil
		hasToolError := decision.ToolError != nil
		count := 0
		if hasAction {
			count++
		}
		if hasActions {
			count++
		}
		if hasFinal {
			count++
		}
		if hasImages {
			count++
		}
		if hasObserveWindow {
			count++
		}
		if hasOverlay {
			count++
		}
		if hasToolError {
			count++
		}
		if count != 1 {
			return b.failedOutcome(turn, b.failure(CodeInvalidResponse, "model response must contain exactly one of action, action batch, final answer, image request, observe window request, overlay message, or tool error", sensitive))
		}

		if hasToolError {
			toolErrorStreak++
			if !b.opts.DisableSafetyGuards && b.opts.MaxRepeatedActions > 0 && toolErrorStreak > b.opts.MaxRepeatedActions {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, toolErrorLoopMessage, sensitive))
			}
			toolErr := *decision.ToolError
			history = appendContextItem(history, ContextItem{Kind: ContextToolError, ToolError: &toolErr}, b.opts.MaxContextItems)
			lastFingerprint = ""
			repeatCount = 0
			if !b.opts.DisableSafetyGuards && mixedProgress.track(mixedDecisionNoProgress, &history, b.opts.MaxContextItems) {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
			}
			continue
		}
		toolErrorStreak = 0

		if hasObserveWindow {
			windowID, refresh, problem := validateObserveWindowSelection(decision.ObserveWindow, latestObs)
			if problem == "" {
				selectedWindowID = windowID
				pendingObserveWindowRefresh = refresh
				freshness.newSource()
				currentPush = nil
				contextReady = false
				lastFingerprint = ""
				repeatCount = 0
				if !refresh {
					mixedProgress.track(mixedDecisionUseful, &history, b.opts.MaxContextItems)
				}
				continue
			}
			toolErr := ToolError{Tool: "observe_window", Message: problem}
			history = appendContextItem(history, ContextItem{Kind: ContextToolError, ToolError: &toolErr}, b.opts.MaxContextItems)
			lastFingerprint = ""
			repeatCount = 0
			if !b.opts.DisableSafetyGuards && mixedProgress.track(mixedDecisionNoProgress, &history, b.opts.MaxContextItems) {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
			}
			continue
		}

		if hasImages {
			imageReq := *decision.RequestImages
			if ierr := b.validateImageRequest(imageReq); ierr != nil {
				return b.failedOutcome(turn, b.failure(ierr.Code, ierr.Message, sensitive))
			}
			if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.State = StateRequestingImages; s.LLM = nil }) {
				return b.cancelledOutcome(turn)
			}
			imageStart := time.Now()
			var requested []ImageRef
			var imageMeta *ImagePullMeta
			var rerr error
			if resultRuntime, ok := b.opts.Adapter.(ImageResultRuntime); ok {
				var imageResult ImageResult
				imageResult, rerr = retryReadOnly(b, turn, &metrics.ImageRetries, turn.ctx, func() (ImageResult, error) {
					return resultRuntime.RequestImagesResult(turn.ctx, imageReq)
				})
				requested = imageResult.Images
				imageMeta = imageResult.Meta
			} else {
				requested, rerr = retryReadOnly(b, turn, &metrics.ImageRetries, turn.ctx, func() ([]ImageRef, error) {
					return b.opts.Adapter.RequestImages(turn.ctx, imageReq)
				})
			}
			recordLatency(&metrics.ImageRequests, &metrics.ImageTotalMs, &metrics.ImageMaxMs, time.Since(imageStart))
			if rerr != nil {
				if b.turnStopped(turn) {
					return b.cancelledOutcome(turn)
				}
				return b.failedOutcome(turn, b.failure(CodeImageRequestFailed, "image request failed: "+rerr.Error(), sensitive))
			}
			if !b.addTurnUsage(turn, func(u *Usage) {
				u.ImagesRequested++
				u.ImagesReceived += uint64(len(requested))
			}) {
				return b.cancelledOutcome(turn)
			}
			imageItem := ContextItem{Kind: ContextImages, Images: requested}
			if len(requested) == 0 {
				imageItem.Images = []ImageRef{}
				if imageMeta != nil {
					metaCopy := *imageMeta
					metaCopy.DegradedReasons = append([]string(nil), imageMeta.DegradedReasons...)
					imageItem.ImageMeta = &metaCopy
				}
			}
			freshness.stampContextImages(&imageItem, false)
			history = appendExplicitImagesContextItem(history, imageItem, b.opts.MaxContextItems)
			// An explicit image request supersedes the transient automatic
			// frame push from the older observation.
			currentPush = nil
			lastFingerprint = ""
			repeatCount = 0
			if !b.opts.DisableSafetyGuards && mixedProgress.track(mixedDecisionNoProgress, &history, b.opts.MaxContextItems) {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
			}
			continue
		}

		if hasOverlay {
			overlayCount++
			if overlayCount > OverlayMaxMessagesPerTurn {
				return b.failedOutcome(turn, b.failure(CodeInvalidOverlay, fmt.Sprintf("overlay message limit (%d) exceeded for this turn", OverlayMaxMessagesPerTurn), sensitive))
			}
			if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.LLM = nil }) {
				return b.cancelledOutcome(turn)
			}
			overlayResult := b.dispatchOverlay(turn, decision.Overlay, latestObs, sensitive)
			if b.turnStopped(turn) {
				return b.cancelledOutcome(turn)
			}
			overlayCopy := overlayResult
			history = appendContextItem(history, ContextItem{Kind: ContextOverlayResult, OverlayResult: &overlayCopy}, b.opts.MaxContextItems)
			lastFingerprint = ""
			repeatCount = 0
			continue
		}

		if hasActions {
			actions := decision.Actions
			if aerr := b.validateActionBatch(actions); aerr != nil {
				return b.failedOutcome(turn, b.failure(aerr.Code, aerr.Message, sensitive))
			}
			fingerprints := make([]string, len(actions))
			for i := range actions {
				actions[i].ID = fmt.Sprintf("turn-%d-step-%d-%d", turn.id, steps, i+1)
				actions[i].TurnID = turn.id
				actions[i].Step = steps
				fingerprints[i] = actionFingerprint(actions[i])
				sensitive = addSensitiveAction(sensitive, actions[i])
			}
			// Loop guard: consecutive identical steps inside one batch, then
			// the existing cross-decision guard using the joined fingerprint.
			if !b.opts.DisableSafetyGuards && b.opts.MaxRepeatedActions > 0 {
				streak := 0
				previous := ""
				for _, fingerprint := range fingerprints {
					if fingerprint == previous {
						streak++
					} else {
						previous = fingerprint
						streak = 1
					}
					if streak > b.opts.MaxRepeatedActions {
						return b.failedOutcome(turn, b.failure(CodeLoopGuard, "repeated identical action detected; stopping loop", sensitive))
					}
				}
			}
			joinedFingerprint := strings.Join(fingerprints, "\n")
			if joinedFingerprint == lastFingerprint {
				repeatCount++
			} else {
				lastFingerprint = joinedFingerprint
				repeatCount = 1
			}
			if !b.opts.DisableSafetyGuards && b.opts.MaxRepeatedActions > 0 && repeatCount > b.opts.MaxRepeatedActions {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, "repeated identical action detected; stopping loop", sensitive))
			}

			results := make([]BatchStepResult, len(actions))
			for i, action := range actions {
				results[i] = BatchStepResult{
					Index:    i + 1,
					ActionID: action.ID,
					Type:     action.Type,
					Status:   "not_started",
					Delivery: DeliveryNotStarted,
				}
			}
			deadline := time.Now().Add(b.batchTimeout())
			delivered := 0
			stoppedAt := 0
			batchCode := ""
			batchMessage := ""
			batchProgress := mixedDecisionNeutral
			for i := range actions {
				if b.turnStopped(turn) {
					return b.cancelledOutcome(turn)
				}
				if time.Now().After(deadline) {
					stoppedAt = i + 1
					batchCode = "batch_timeout"
					batchMessage = fmt.Sprintf("batch timed out before step %d", i+1)
					break
				}
				action := actions[i]
				if !b.opts.DisableSafetyGuards && failedActionAttempts[fingerprints[i]] >= maxFailedActionAttempts {
					return b.failedOutcome(turn, b.failure(CodeLoopGuard, repeatedFailedActionLoopMessage, sensitive))
				}
				if !b.opts.DisableSafetyGuards && desktopClicks.blocked(action, latestObs) {
					return b.failedOutcome(turn, b.failure(CodeLoopGuard, desktopClickLoopMessage, sensitive))
				}
				history = appendContextItem(history, ContextItem{Kind: ContextAction, Action: &actions[i]}, b.opts.MaxContextItems)
				if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.State = StateActing; s.LLM = nil }) {
					return b.cancelledOutcome(turn)
				}
				actionMetric := ActionMetrics{
					Step:       steps,
					Type:       string(action.Type),
					BatchIndex: i + 1,
					BatchSize:  len(actions),
				}
				result, fail, cancelled := b.submitAndResolveAction(turn, action, sensitive, &actionMetric)
				metrics.Actions = append(metrics.Actions, actionMetric)
				metrics.ActionTotalMs += actionMetric.TotalMs
				metrics.ConsentWaitTotalMs += actionMetric.ConsentWaitMs
				if cancelled {
					return b.cancelledOutcome(turn)
				}
				if fail != nil {
					return b.failedOutcome(turn, fail)
				}
				desktopClicks.record(action, latestObs, result)
				if action.IsWrite() && actionDispatchedResult(result) {
					freshness.recordWriteAction(action.ID)
				}
				batchProgress = mergeMixedProgressDecision(batchProgress, actionProgressDecision(action, result))
				results[i].Status = string(result.Status)
				results[i].Delivery = result.Delivery
				results[i].ErrorCode = result.ErrorCode
				results[i].ErrorMessage = result.ErrorMessage
				recordFailedActionOutcome(failedActionAttempts, fingerprints[i], result)
				if result.Status == ActionStatusDelivered && result.Delivery == DeliveryDelivered {
					delivered++
					continue
				}
				stoppedAt = i + 1
				batchCode = result.ErrorCode
				if batchCode == "" {
					batchCode = "action_not_delivered"
				}
				batchMessage = result.ErrorMessage
				break
			}

			batchStatus := "failed"
			switch {
			case delivered == len(actions):
				batchStatus = "completed"
			case delivered > 0:
				batchStatus = "partial"
			}
			batch := BatchResult{
				Status:       batchStatus,
				Total:        len(actions),
				Delivered:    delivered,
				StoppedAt:    stoppedAt,
				ErrorCode:    batchCode,
				ErrorMessage: batchMessage,
				Steps:        results,
			}
			history = appendContextItem(history, ContextItem{Kind: ContextBatchResult, BatchResult: &batch}, b.opts.MaxContextItems)
			if !b.opts.DisableSafetyGuards && mixedProgress.track(batchProgress, &history, b.opts.MaxContextItems) {
				return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
			}
			contextReady = false
			continue
		}

		if hasFinal {
			return turnOutcome{
				token:       turn.token,
				turnID:      turn.id,
				kind:        turnOutcomeCompleted,
				finalAnswer: decision.FinalAnswer,
			}
		}

		action := *decision.Action
		if aerr := validateAction(action); aerr != nil {
			return b.failedOutcome(turn, b.failure(aerr.Code, aerr.Message, sensitive))
		}
		action.ID = fmt.Sprintf("turn-%d-step-%d", turn.id, steps)
		action.TurnID = turn.id
		action.Step = steps

		if !b.opts.DisableSafetyGuards && desktopClicks.blocked(action, latestObs) {
			return b.failedOutcome(turn, b.failure(CodeLoopGuard, desktopClickLoopMessage, sensitive))
		}
		fingerprint := actionFingerprint(action)
		if !b.opts.DisableSafetyGuards && failedActionAttempts[fingerprint] >= maxFailedActionAttempts {
			return b.failedOutcome(turn, b.failure(CodeLoopGuard, repeatedFailedActionLoopMessage, sensitive))
		}
		if fingerprint == lastFingerprint {
			repeatCount++
		} else {
			lastFingerprint = fingerprint
			repeatCount = 1
		}
		if !b.opts.DisableSafetyGuards && b.opts.MaxRepeatedActions > 0 && repeatCount > b.opts.MaxRepeatedActions {
			return b.failedOutcome(turn, b.failure(CodeLoopGuard, "repeated identical action detected; stopping loop", sensitive))
		}
		sensitive = addSensitiveAction(sensitive, action)
		history = appendContextItem(history, ContextItem{Kind: ContextAction, Action: &action}, b.opts.MaxContextItems)

		if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.State = StateActing; s.LLM = nil }) {
			return b.cancelledOutcome(turn)
		}
		actionMetric := ActionMetrics{Step: action.Step, Type: string(action.Type)}
		result, fail, cancelled := b.submitAndResolveAction(turn, action, sensitive, &actionMetric)
		metrics.Actions = append(metrics.Actions, actionMetric)
		metrics.ActionTotalMs += actionMetric.TotalMs
		metrics.ConsentWaitTotalMs += actionMetric.ConsentWaitMs
		if cancelled {
			return b.cancelledOutcome(turn)
		}
		if fail != nil {
			return b.failedOutcome(turn, fail)
		}
		if b.turnStopped(turn) {
			return b.cancelledOutcome(turn)
		}
		recordFailedActionOutcome(failedActionAttempts, fingerprint, result)
		desktopClicks.record(action, latestObs, result)
		if action.IsWrite() && actionDispatchedResult(result) {
			freshness.recordWriteAction(action.ID)
		}
		if result.Observation != nil {
			sensitive = addSensitive(sensitive, result.Observation.Text)
		}
		resultCopy := result
		if result.Observation != nil {
			obsCopy := *result.Observation
			freshness.stampObservation(&obsCopy)
			// The latest observation is stored separately below; do not retain
			// old observation/image pointers in action-result history during
			// long tasks. Seal the previous accepted observation into bounded
			// history before replacing it.
			resultCopy.Observation = nil
			history = appendContextItem(history, ContextItem{Kind: ContextActionResult, ActionResult: &resultCopy}, b.opts.MaxContextItems)
			history = b.sealObservationHistory(history, latestObs, currentPush)
			history = appendObservationContextItem(history, ContextItem{Kind: ContextObservation, Observation: &obsCopy}, b.opts.MaxContextItems)
			latestObs = &obsCopy
			currentPush = nil
		} else {
			history = appendContextItem(history, ContextItem{Kind: ContextActionResult, ActionResult: &resultCopy}, b.opts.MaxContextItems)
		}
		if !b.opts.DisableSafetyGuards && mixedProgress.track(actionProgressDecision(action, result), &history, b.opts.MaxContextItems) {
			return b.failedOutcome(turn, b.failure(CodeLoopGuard, mixedNoProgressLoopMessage, sensitive))
		}
		contextReady = false
	}
}

// dispatchOverlay validates a model overlay message, checks element anchors
// against the latest observation and forwards it to the optional adapter
// OverlayRuntime. Failures are returned as an overlay_result context entry so
// the model can correct itself within the normal bounded step loop; an overlay
// is never treated as an OS input action or consent approval.
func (b *Backend) dispatchOverlay(turn *activeTurn, raw *OverlayMessage, latest *Observation, sensitive []string) OverlayResult {
	if raw == nil {
		return OverlayFailedResult(OverlayErrorInvalid, "overlay message is missing")
	}
	secrets := make([]string, 0, len(b.secretValues)+len(sensitive))
	secrets = append(secrets, b.secretValues...)
	secrets = append(secrets, sensitive...)
	normalized, aerr := NormalizeOverlayMessage(*raw, secrets...)
	if aerr != nil {
		return OverlayFailedResult(OverlayErrorInvalid, aerr.Message)
	}
	if aerr := ValidateOverlayAnchors(normalized, latest); aerr != nil {
		return OverlayFailedResult(OverlayErrorInvalidAnchor, aerr.Message)
	}
	overlayAdapter, ok := b.opts.Adapter.(OverlayRuntime)
	if !ok || overlayAdapter == nil {
		return OverlayFailedResult(OverlayErrorUIUnavailable, "runtime adapter does not support overlay messages")
	}
	result, err := overlayAdapter.ShowOverlay(turn.ctx, normalized)
	if err != nil {
		fail := b.failure(CodeInvalidOverlay, "overlay show failed: "+err.Error(), sensitive)
		return OverlayFailedResult(OverlayErrorRuntime, fail.message)
	}
	if result.OverlayID == "" && result.Status == "" {
		success := OverlaySuccessResult(result.OverlayID, result.Delivered)
		success.Revision = result.Revision
		success.Duplicate = result.Duplicate
		if result.Note != "" {
			success.Note = result.Note
		}
		result = success
	}
	switch result.Status {
	case OverlayResultStatusShown:
		result.Status = OverlayResultStatusShown
		if result.Delivery == "" {
			result.Delivery = DeliveryDelivered
		}
		if result.Delivery == DeliveryDelivered && result.Note == "" {
			if result.Duplicate {
				result.Note = OverlayDuplicateResultNote
			} else {
				result.Note = OverlayRenderedResultNote
			}
		}
	case OverlayResultStatusCleared:
		result.Status = OverlayResultStatusCleared
		if result.Delivery == "" {
			result.Delivery = DeliveryDelivered
		}
		if result.Note == "" {
			result.Note = OverlayClearedResultNote
		}
	case "":
		result.Status = OverlayResultStatusFailed
		if result.Delivery == "" {
			result.Delivery = DeliveryNotStarted
		}
	}
	if result.Note == "" && result.Status != OverlayResultStatusShown && result.Status != OverlayResultStatusCleared {
		result.Note = "overlay message was not displayed"
	}
	return result
}

func (b *Backend) submitAndResolveAction(turn *activeTurn, action Action, sensitive []string, metrics *ActionMetrics) (ActionResult, *turnFailure, bool) {
	actionStart := time.Now()
	if metrics != nil {
		metrics.ActionID = action.ID
		if metrics.Type == "" {
			metrics.Type = string(action.Type)
		}
		if metrics.TargetKind == "" {
			if kind, ok := action.Target["kind"].(string); ok {
				metrics.TargetKind = RedactAndBound(kind, 32)
			}
		}
		metrics.TargetSummary = summarizeActionTarget(action.Target)
		metrics.ParamsSummary = summarizeActionParams(action.Params)
		b.notifyAction("started", *metrics)
	}
	defer func() {
		if metrics != nil {
			metrics.TotalMs = roundMillis(durationMillis(time.Since(actionStart)))
			b.notifyAction("finished", *metrics)
		}
	}()
	waiter := b.registerActionWaiter(action.ID)
	defer b.unregisterActionWaiter(action.ID)

	if !turn.beginAction(action.ID) {
		if metrics != nil {
			metrics.Status = string(ActionStatusCancelled)
			metrics.ErrorCode = "cancelled"
		}
		return ActionResult{}, nil, true
	}
	defer turn.endAction(action.ID)

	if !b.addTurnUsage(turn, func(u *Usage) { u.ActionsSubmitted++ }) {
		if metrics != nil {
			metrics.Status = string(ActionStatusCancelled)
			metrics.ErrorCode = "cancelled"
		}
		return ActionResult{}, nil, true
	}

	submitStart := time.Now()
	result, err := b.opts.Adapter.SubmitAction(turn.ctx, action)
	if metrics != nil {
		metrics.SubmitMs = roundMillis(durationMillis(time.Since(submitStart)))
	}
	if b.turnStopped(turn) {
		if metrics != nil {
			metrics.Status = string(ActionStatusCancelled)
			metrics.ErrorCode = "cancelled"
		}
		return ActionResult{}, nil, true
	}
	if err != nil {
		raw := "action submission failed: " + err.Error()
		if metrics != nil {
			metrics.Status = string(ActionStatusFailed)
			metrics.ErrorMessage = b.redactActionErrorMessage(raw, sensitive)
		}
		if action.IsWrite() {
			// A submission error may occur after input reached the runtime. Never
			// auto-retry a write action and surface the uncertain delivery.
			if metrics != nil {
				metrics.ErrorCode = string(CodeActionDeliveryUnknown)
			}
			return ActionResult{}, b.failure(CodeActionDeliveryUnknown, raw+"; delivery unknown, not retried", sensitive), false
		}
		if metrics != nil {
			metrics.ErrorCode = string(CodeActionError)
		}
		return ActionResult{}, b.failure(CodeActionError, raw, sensitive), false
	}

	result = normalizeActionResult(action, result)
	if aerr := validateActionResult(result); aerr != nil {
		if metrics != nil {
			metrics.Status = string(result.Status)
			metrics.ErrorCode = string(CodeInvalidResponse)
			metrics.ErrorMessage = b.redactActionErrorMessage(aerr.Message, sensitive)
		}
		return ActionResult{}, b.failure(CodeInvalidResponse, aerr.Message, sensitive), false
	}

	if result.Status == ActionStatusAwaitingConsent {
		if result.Consent == nil {
			if metrics != nil {
				metrics.Status = string(result.Status)
				metrics.ErrorCode = string(CodeInvalidResponse)
				metrics.ErrorMessage = "awaiting consent result missing consent request"
			}
			return ActionResult{}, b.failure(CodeInvalidResponse, "awaiting consent result missing consent request", sensitive), false
		}
		consent := *result.Consent
		if consent.ActionID == "" {
			consent.ActionID = action.ID
		}
		if consent.ID == "" {
			if metrics != nil {
				metrics.Status = string(result.Status)
				metrics.ErrorCode = string(CodeInvalidResponse)
				metrics.ErrorMessage = "consent request missing id"
			}
			return ActionResult{}, b.failure(CodeInvalidResponse, "consent request missing id", sensitive), false
		}
		if !b.setTurnState(turn, EventConsentRequired, func(s *StatusSnapshot) { s.State = StateAwaitingConsent; s.LLM = nil }) {
			if metrics != nil {
				metrics.Status = string(ActionStatusCancelled)
				metrics.ErrorCode = "cancelled"
			}
			return ActionResult{}, nil, true
		}
		b.addTurnUsage(turn, func(u *Usage) { u.ConsentsRequested++ })
		b.registerConsentMapping(consent.ID, action.ID)
		defer b.unregisterConsentMapping(consent.ID, action.ID)

		consentStart := time.Now()
		resolved, fail, cancelled := b.waitForConsentResolution(turn, action, consent, waiter, sensitive)
		if metrics != nil {
			metrics.ConsentRequired = true
			metrics.ConsentWaitMs = roundMillis(durationMillis(time.Since(consentStart)))
		}
		if cancelled {
			if metrics != nil {
				metrics.Status = string(ActionStatusCancelled)
				metrics.ErrorCode = "cancelled"
			}
			return ActionResult{}, nil, true
		}
		if fail != nil {
			if metrics != nil {
				metrics.Status = string(ActionStatusFailed)
				metrics.ErrorCode = string(fail.code)
				metrics.ErrorMessage = b.redactActionErrorMessage(fail.message, sensitive)
			}
			return ActionResult{}, fail, false
		}
		result = normalizeActionResult(action, resolved)
		if aerr := validateActionResult(result); aerr != nil {
			if metrics != nil {
				metrics.Status = string(result.Status)
				metrics.ErrorCode = string(CodeInvalidResponse)
				metrics.ErrorMessage = b.redactActionErrorMessage(aerr.Message, sensitive)
			}
			return ActionResult{}, b.failure(CodeInvalidResponse, aerr.Message, sensitive), false
		}
		if result.Status == ActionStatusAwaitingConsent {
			if metrics != nil {
				metrics.Status = string(result.Status)
				metrics.ErrorCode = string(CodeInvalidResponse)
				metrics.ErrorMessage = "action remained awaiting consent after resolution"
			}
			return ActionResult{}, b.failure(CodeInvalidResponse, "action remained awaiting consent after resolution", sensitive), false
		}
	}

	if b.turnStopped(turn) {
		if metrics != nil {
			metrics.Status = string(ActionStatusCancelled)
			metrics.ErrorCode = "cancelled"
		}
		return ActionResult{}, nil, true
	}
	if metrics != nil {
		metrics.Status = string(result.Status)
		metrics.Delivery = string(result.Delivery)
		metrics.ErrorCode = result.ErrorCode
		if metrics.TargetKind == "" {
			if kind, ok := action.Target["kind"].(string); ok {
				metrics.TargetKind = RedactAndBound(kind, 32)
			}
		}
		if result.ErrorMessage != "" {
			metrics.ErrorMessage = b.redactActionErrorMessage(result.ErrorMessage, sensitive)
		}
		if summary := summarizeWindowDiscovery(result.WindowDiscovery); summary != "" {
			metrics.WindowDiscovery = summary
		}
		if result.BoundWindowID > 0 {
			metrics.BoundWindowID = result.BoundWindowID
		}
	}
	if action.IsWrite() && (result.Delivery == DeliveryUnknown || result.Delivery == DeliveryPartial || result.Status == ActionStatusUnknown) {
		detail := fmt.Sprintf("write action delivery is unknown or partial; not retried (status=%s delivery=%s", result.Status, result.Delivery)
		if result.ErrorCode != "" {
			detail += " code=" + result.ErrorCode
		}
		if result.ErrorMessage != "" {
			detail += " message=" + result.ErrorMessage
		}
		detail += ")"
		if metrics != nil {
			metrics.ErrorCode = string(CodeActionDeliveryUnknown)
			metrics.ErrorMessage = b.redactActionErrorMessage(detail, sensitive)
		}
		return ActionResult{}, b.failure(CodeActionDeliveryUnknown, detail, sensitive), false
	}
	return result, nil, false
}

func (b *Backend) notifyAction(phase string, metrics ActionMetrics) {
	if b.opts.OnAction == nil {
		return
	}
	ev := ActionEvent{Phase: phase, ActionMetrics: metrics}
	func() {
		defer func() { _ = recover() }()
		b.opts.OnAction(ev)
	}()
}

// redactActionErrorMessage redacts runtime/adapter error text with credentials,
// user input, observations and action target/params values. Previous error
// messages are intentionally not treated as secrets so identical stale-target
// diagnostics are not replaced by "[REDACTED]" in logs.
func (b *Backend) redactActionErrorMessage(message string, sensitive []string) string {
	secrets := make([]string, 0, len(b.secretValues)+len(sensitive))
	secrets = append(secrets, b.secretValues...)
	secrets = append(secrets, sensitive...)
	return RedactAndBound(message, 200, secrets...)
}

func (b *Backend) waitForConsentResolution(turn *activeTurn, action Action, consent ConsentRequest, waiter <-chan RuntimeEvent, sensitive []string) (ActionResult, *turnFailure, bool) {
	if err := b.runtimeEventsUnavailable(); err != nil {
		b.requestCancelAction(action.ID, "consent_events_unavailable")
		return ActionResult{}, &turnFailure{code: err.Code, message: err.Message}, false
	}

	var timer *time.Timer
	var timerC <-chan time.Time
	if !consent.ExpiresAt.IsZero() {
		wait := time.Until(consent.ExpiresAt)
		if wait <= 0 {
			b.requestCancelAction(action.ID, "consent_timeout")
			return timeoutConsentResult(action.ID), nil, false
		}
		timer = time.NewTimer(wait)
		defer timer.Stop()
		timerC = timer.C
	}

	for {
		select {
		case <-turn.ctx.Done():
			return ActionResult{}, nil, true
		case <-timerC:
			b.requestCancelAction(action.ID, "consent_timeout")
			return timeoutConsentResult(action.ID), nil, false
		case ev, ok := <-waiter:
			if !ok {
				return ActionResult{}, b.failure(CodeRuntimeEventError, "runtime event stream closed while awaiting consent", sensitive), false
			}
			if ev.ActionID != "" && ev.ActionID != action.ID {
				continue
			}
			if ev.ActionID == "" && ev.ConsentID != "" && ev.ConsentID != consent.ID {
				continue
			}
			switch ev.Kind {
			case RuntimeEventConsentDecided:
				if ev.Result != nil {
					return *ev.Result, nil, false
				}
				switch ev.Decision {
				case ConsentApproved:
					// Approval resolves the pending challenge: stop the local
					// expiry timer so a delayed action result after ExpiresAt
					// still succeeds instead of timing out.
					if timer != nil {
						if !timer.Stop() {
							select {
							case <-timer.C:
							default:
							}
						}
						timerC = nil
					}
					if !b.setTurnState(turn, EventSnapshot, func(s *StatusSnapshot) { s.State = StateActing; s.LLM = nil }) {
						return ActionResult{}, nil, true
					}
				case ConsentDenied:
					return ActionResult{
						ActionID:     action.ID,
						Status:       ActionStatusDenied,
						Delivery:     DeliveryNotStarted,
						ErrorCode:    "safety/consent_denied",
						ErrorMessage: "consent denied by user",
					}, nil, false
				case ConsentTimedOut:
					return timeoutConsentResult(action.ID), nil, false
				case ConsentCancelled:
					return ActionResult{
						ActionID:     action.ID,
						Status:       ActionStatusCancelled,
						Delivery:     DeliveryNotStarted,
						ErrorCode:    "safety/consent_cancelled",
						ErrorMessage: "consent request cancelled",
					}, nil, false
				case ConsentError:
					code := ev.ErrorCode
					if code == "" {
						code = "safety/consent_error"
					}
					return ActionResult{
						ActionID:     action.ID,
						Status:       ActionStatusFailed,
						Delivery:     DeliveryNotStarted,
						ErrorCode:    code,
						ErrorMessage: "consent decision error",
					}, nil, false
				default:
					return ActionResult{}, b.failure(CodeInvalidResponse, "unknown consent decision", sensitive), false
				}
			case RuntimeEventActionResult:
				if ev.Result == nil {
					return ActionResult{}, b.failure(CodeInvalidResponse, "action result event missing result", sensitive), false
				}
				return *ev.Result, nil, false
			case RuntimeEventError:
				delivery := DeliveryNotStarted
				if action.IsWrite() {
					delivery = DeliveryUnknown
				}
				code := ev.ErrorCode
				if code == "" {
					code = "runtime/error"
				}
				return ActionResult{
					ActionID:     action.ID,
					Status:       ActionStatusFailed,
					Delivery:     delivery,
					ErrorCode:    code,
					ErrorMessage: "runtime reported an error for action",
				}, nil, false
			default:
				continue
			}
		}
	}
}

func timeoutConsentResult(actionID string) ActionResult {
	return ActionResult{
		ActionID:     actionID,
		Status:       ActionStatusTimeout,
		Delivery:     DeliveryNotStarted,
		ErrorCode:    "safety/consent_timeout",
		ErrorMessage: "consent request timed out",
	}
}

func normalizeActionResult(action Action, result ActionResult) ActionResult {
	if result.ActionID == "" {
		result.ActionID = action.ID
	}
	if result.Delivery == "" {
		switch result.Status {
		case ActionStatusDelivered:
			result.Delivery = DeliveryDelivered
		case ActionStatusUnknown:
			result.Delivery = DeliveryUnknown
		case ActionStatusAwaitingConsent, ActionStatusDenied, ActionStatusCancelled, ActionStatusTimeout:
			result.Delivery = DeliveryNotStarted
		case ActionStatusFailed, ActionStatusInterrupted:
			if action.IsWrite() {
				result.Delivery = DeliveryUnknown
			} else {
				result.Delivery = DeliveryNotStarted
			}
		}
	}
	return result
}

func validateActionResult(result ActionResult) *AgentError {
	switch result.Status {
	case ActionStatusAwaitingConsent, ActionStatusDelivered, ActionStatusFailed, ActionStatusDenied,
		ActionStatusCancelled, ActionStatusInterrupted, ActionStatusTimeout, ActionStatusUnknown:
	default:
		return newAgentError(CodeInvalidResponse, "unknown action result status")
	}
	switch result.Delivery {
	case DeliveryNotStarted, DeliveryDelivered, DeliveryPartial, DeliveryUnknown:
	default:
		return newAgentError(CodeInvalidResponse, "unknown action delivery status")
	}
	return nil
}

func validateAction(action Action) *AgentError {
	switch action.Type {
	case ActionClick, ActionHover, ActionMove, ActionTypeText, ActionPressKey, ActionSetValue, ActionScroll,
		ActionDrag, ActionLaunchApp, ActionFocus, ActionWait:
		return nil
	case "":
		return newAgentError(CodeInvalidAction, "action type is required")
	default:
		return newAgentError(CodeInvalidAction, "unsupported action type")
	}
}

// batchTimeout is the wall-clock budget for one action batch.
func (b *Backend) batchTimeout() time.Duration {
	if b.batchTimeoutOverride > 0 {
		return b.batchTimeoutOverride
	}
	return MaxBatchTimeoutMs * time.Millisecond
}

// validateActionBatch checks the whole batch before any step has a side
// effect: step count, per-step action validity, shared target snapshot, text
// budget and wait budget.
func (b *Backend) validateActionBatch(actions []Action) *AgentError {
	if len(actions) == 0 || len(actions) > MaxBatchSteps {
		return newAgentError(CodeInvalidAction, fmt.Sprintf("action batch must contain between 1 and %d steps", MaxBatchSteps))
	}
	snapshotID := ""
	textBytes := 0
	waitMs := int64(0)
	for i, action := range actions {
		if aerr := validateAction(action); aerr != nil {
			return newAgentError(aerr.Code, fmt.Sprintf("batch step %d: %s", i+1, aerr.Message))
		}
		textBytes += batchTextBytes(action.Params)
		if textBytes > MaxBatchTextBytes {
			return newAgentError(CodeInvalidAction, fmt.Sprintf("action batch text exceeds %d bytes", MaxBatchTextBytes))
		}
		if action.Type == ActionWait {
			if ms, ok := batchWaitValue(action.Params["durationMs"]); ok {
				waitMs += ms
			}
			if waitMs > MaxBatchWaitMs {
				return newAgentError(CodeInvalidAction, fmt.Sprintf("action batch wait exceeds %d ms", MaxBatchWaitMs))
			}
			continue
		}
		raw, exists := action.Target["snapshotId"]
		sid, isString := raw.(string)
		if !exists || !isString || strings.TrimSpace(sid) == "" {
			return newAgentError(CodeInvalidAction, fmt.Sprintf("batch step %d requires target.snapshotId from the latest observation", i+1))
		}
		if snapshotID == "" {
			snapshotID = sid
		} else if sid != snapshotID {
			return newAgentError(CodeInvalidAction, "action batch steps must all use the same target.snapshotId from the latest observation")
		}
	}
	return nil
}

// batchTextBytes sums the byte length of typed text params for the batch text
// budget. It never returns the text itself.
func batchTextBytes(params map[string]any) int {
	total := 0
	for _, key := range []string{"text", "value"} {
		if s, ok := params[key].(string); ok {
			total += len(s)
		}
	}
	return total
}

// batchWaitValue accepts a numeric wait duration and ignores non-numeric or
// negative values. Values beyond the batch cap are clamped to cap+1 so the
// caller reports the budget violation without overflowing.
func batchWaitValue(raw any) (int64, bool) {
	var v float64
	switch n := raw.(type) {
	case float64:
		v = n
	case int:
		v = float64(n)
	case int64:
		v = float64(n)
	default:
		return 0, false
	}
	if v < 0 {
		return 0, false
	}
	if v > float64(MaxBatchWaitMs) {
		return MaxBatchWaitMs + 1, true
	}
	return int64(v), true
}

func (b *Backend) validateImageRequest(req ImageRequest) *AgentError {
	switch req.Kind {
	case ImageLatest:
		if req.Count < 0 || req.Count > 1 {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("latest image request count must be 0 or 1, got %d", req.Count))
		}
		if req.WindowMs != 0 || req.EndMs != 0 || req.MaxFrames != 0 {
			return newAgentError(CodeInvalidImageRequest, "latest image request must not set window fields")
		}
	case ImageLastN:
		if req.Count <= 0 {
			return newAgentError(CodeInvalidImageRequest, "last_n image request requires count >= 1")
		}
		if req.Count > b.opts.MaxImagesPerRequest {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("image request count exceeds limit %d", b.opts.MaxImagesPerRequest))
		}
		if req.WindowMs != 0 || req.EndMs != 0 || req.MaxFrames != 0 {
			return newAgentError(CodeInvalidImageRequest, "last_n image request must not set window fields")
		}
	case ImageWindow:
		if req.Count != 0 {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("window image request count must be 0, got %d", req.Count))
		}
		windowMs := req.WindowMs
		if windowMs == 0 {
			windowMs = DefaultImageWindowMs
		} else if windowMs < MinImageWindowMs || windowMs > MaxImageWindowMs {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("window image request windowMs must be within [%d,%d], got %d", MinImageWindowMs, MaxImageWindowMs, req.WindowMs))
		}
		if req.EndMs < 0 || req.EndMs >= windowMs {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("window image request endMs must be within [0,%d), got %d", windowMs, req.EndMs))
		}
		maxFrames := req.MaxFrames
		if maxFrames == 0 {
			maxFrames = DefaultImageWindowFrames
		} else if maxFrames < 1 || maxFrames > MaxImageWindowFrames {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("window image request maxFrames must be within [1,%d], got %d", MaxImageWindowFrames, req.MaxFrames))
		}
		if maxFrames > b.opts.MaxImagesPerRequest {
			return newAgentError(CodeInvalidImageRequest, fmt.Sprintf("window image request maxFrames exceeds limit %d", b.opts.MaxImagesPerRequest))
		}
	default:
		return newAgentError(CodeInvalidImageRequest, "unsupported image request kind")
	}
	return nil
}

func (b *Backend) turnStopped(turn *activeTurn) bool {
	return turn.isStopped() || turn.ctx.Err() != nil
}

// isTransientReadError reports whether a read-only Observe/image-pull error is
// explicitly transient. Context cancellation and all deterministic errors are
// never retried.
func isTransientReadError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var te temporaryError
	if errors.As(err, &te) && te != nil {
		return te.Temporary()
	}
	return false
}

func readRetryDelay(failedAttempt int) time.Duration {
	if failedAttempt < 1 {
		failedAttempt = 1
	}
	delay := readRetryInitialDelay << (failedAttempt - 1)
	if delay > readRetryMaxDelay || delay <= 0 {
		delay = readRetryMaxDelay
	}
	return delay
}

// retryReadOnly runs a read-only Observe/image-pull call with a small bounded
// number of attempts and backoff. Before/after each attempt it checks context
// cancellation and turn stop; non-transient failures return immediately.
func retryReadOnly[T any](b *Backend, turn *activeTurn, retryCounter *int, ctx context.Context, call func() (T, error)) (T, error) {
	var zero T
	if ctx == nil {
		ctx = context.Background()
	}
	stopped := func() bool {
		return ctx.Err() != nil || (turn != nil && turn.isStopped())
	}
	var lastErr error
	for attempt := 1; attempt <= readRetryMaxAttempts; attempt++ {
		if stopped() {
			if lastErr != nil {
				return zero, lastErr
			}
			if err := ctx.Err(); err != nil {
				return zero, err
			}
			return zero, context.Canceled
		}
		if attempt > 1 && retryCounter != nil {
			*retryCounter = *retryCounter + 1
		}
		value, err := call()
		if err == nil {
			if stopped() {
				return zero, context.Canceled
			}
			return value, nil
		}
		lastErr = err
		if stopped() {
			return zero, err
		}
		if !isTransientReadError(err) || attempt >= readRetryMaxAttempts {
			return zero, err
		}
		timer := time.NewTimer(readRetryDelay(attempt))
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return zero, err
		case <-timer.C:
		}
		if stopped() {
			return zero, err
		}
	}
	if lastErr == nil {
		lastErr = context.Canceled
	}
	return zero, lastErr
}

func (b *Backend) cancelledOutcome(turn *activeTurn) turnOutcome {
	status := TurnStatusCancelled
	if turn.stopReason() == stopReasonInterrupt {
		status = TurnStatusSuperseded
	}
	return turnOutcome{
		token:      turn.token,
		turnID:     turn.id,
		kind:       turnOutcomeCancelled,
		turnStatus: status,
	}
}

func (b *Backend) failedOutcome(turn *activeTurn, fail *turnFailure) turnOutcome {
	return turnOutcome{
		token:  turn.token,
		turnID: turn.id,
		kind:   turnOutcomeFailed,
		err:    &AgentError{Code: fail.code, Message: fail.message},
	}
}

func (b *Backend) failure(code ErrorCode, raw string, sensitive []string) *turnFailure {
	secrets := make([]string, 0, len(b.secretValues)+len(sensitive))
	secrets = append(secrets, b.secretValues...)
	secrets = append(secrets, sensitive...)
	message := RedactAndBound(raw, b.opts.MaxErrorChars, secrets...)
	return &turnFailure{code: code, message: message}
}

func (b *Backend) setLLMStatusLocked(s *StatusSnapshot, turnID uint64, step int, phase ProviderPhase, summary string, now time.Time) {
	b.llmSeq++
	s.LLM = &LLMStatus{
		Version:         LLMStatusSchemaVersion,
		Phase:           phase,
		TurnID:          turnID,
		Step:            step,
		Seq:             b.llmSeq,
		ThinkingSummary: summary,
		UpdatedAt:       now,
	}
}

// applyProviderPhase applies one provider streaming phase event from an
// in-flight turn. Stale events from stopped/superseded turns are dropped; the
// optional thinking summary is sanitized, redacted, bounded and rate-limited.
func (b *Backend) applyProviderPhase(turn *activeTurn, step int, ev PhaseEvent, redactor *Redactor) {
	if turn == nil || !ev.Phase.Valid() {
		return
	}
	now := statusNow()
	summary := ""
	if ev.Phase == PhaseThinking && !b.opts.DisableThinkingSummary && ev.ThinkingSummary != "" {
		var secrets []string
		if redactor != nil {
			secrets = redactor.snapshot()
		}
		summary = SanitizeThinkingSummary(ev.ThinkingSummary, DefaultThinkingSummaryMaxRunes, secrets...)
	}

	b.statusMu.Lock()
	if b.activeToken != turn.token || turn.isStopped() {
		b.statusMu.Unlock()
		return
	}
	s := &b.status
	cur := s.LLM
	sameStep := cur != nil && cur.TurnID == turn.id && cur.Step == step
	if sameStep && cur.Phase == ev.Phase && cur.ThinkingSummary == summary {
		b.statusMu.Unlock()
		return
	}
	if sameStep && cur.Phase == PhaseThinking && ev.Phase == PhaseThinking && summary != cur.ThinkingSummary {
		if !cur.UpdatedAt.IsZero() && now.Sub(cur.UpdatedAt) < ThinkingSummaryMinInterval {
			b.statusMu.Unlock()
			return
		}
	}
	b.setLLMStatusLocked(s, turn.id, step, ev.Phase, summary, now)
	s.Revision++
	s.UpdatedAt = now
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     EventLLMPhase,
		Notice:   s.Notice,
		Snapshot: snap,
		At:       now,
	})
	b.statusMu.Unlock()
}

func (b *Backend) setTurnState(turn *activeTurn, kind StatusEventKind, mutate func(*StatusSnapshot)) bool {
	b.statusMu.Lock()
	if b.activeToken != turn.token || turn.isStopped() {
		b.statusMu.Unlock()
		return false
	}
	if mutate != nil {
		mutate(&b.status)
	}
	s := &b.status
	s.Revision++
	s.UpdatedAt = statusNow()
	snap := cloneStatusSnapshot(*s)
	b.events.publish(StatusEvent{
		Version:  StatusSchemaVersion,
		Kind:     kind,
		Notice:   s.Notice,
		Snapshot: snap,
		At:       snap.UpdatedAt,
	})
	b.statusMu.Unlock()
	return true
}

func (b *Backend) addTurnUsage(turn *activeTurn, mutate func(*Usage)) bool {
	b.statusMu.Lock()
	if b.activeToken != turn.token || turn.isStopped() {
		b.statusMu.Unlock()
		return false
	}
	mutate(&b.status.Usage)
	b.statusMu.Unlock()
	return true
}

func (b *Backend) ensureRuntimeEvents() {
	if b.adapter() == nil {
		return
	}
	b.waitersMu.Lock()
	if b.runtimeEventsStarted {
		b.waitersMu.Unlock()
		return
	}
	b.runtimeEventsStarted = true
	b.waitersMu.Unlock()

	ch, err := b.opts.Adapter.SubscribeEvents(b.runCtx)

	b.waitersMu.Lock()
	defer b.waitersMu.Unlock()
	if err != nil {
		fail := b.failure(CodeRuntimeEventError, "runtime event subscription failed: "+err.Error(), nil)
		b.runtimeEventsErr = &AgentError{Code: fail.code, Message: fail.message}
		return
	}
	if ch == nil {
		b.runtimeEventsErr = newAgentError(CodeRuntimeEventError, "runtime event subscription returned no channel")
		return
	}
	b.eventsCh = ch
	done := make(chan struct{})
	b.pumpDone = done
	go b.pumpRuntimeEvents(ch, done)
}

func (b *Backend) adapter() RuntimeAdapter {
	return b.opts.Adapter
}

func (b *Backend) pumpRuntimeEvents(ch <-chan RuntimeEvent, done chan struct{}) {
	defer close(done)
	for {
		select {
		case <-b.runCtx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				b.handleRuntimeEventsClosed()
				return
			}
			b.dispatchRuntimeEvent(ev)
		}
	}
}

func (b *Backend) handleRuntimeEventsClosed() {
	b.waitersMu.Lock()
	defer b.waitersMu.Unlock()
	b.runtimeEventsClosed = true
	for id, waiter := range b.waiters {
		close(waiter)
		delete(b.waiters, id)
	}
	b.consentWaiters = make(map[string]string)
}

func (b *Backend) dispatchRuntimeEvent(ev RuntimeEvent) {
	b.waitersMu.Lock()
	defer b.waitersMu.Unlock()
	if b.runtimeEventsClosed {
		return
	}
	actionID := ev.ActionID
	if actionID == "" && ev.ConsentID != "" {
		actionID = b.consentWaiters[ev.ConsentID]
	}
	if actionID == "" && ev.Result != nil {
		actionID = ev.Result.ActionID
		if actionID == "" && ev.Result.Consent != nil {
			actionID = ev.Result.Consent.ActionID
		}
	}
	if actionID == "" {
		return
	}
	waiter := b.waiters[actionID]
	if waiter == nil {
		return
	}
	select {
	case waiter <- ev:
	default:
		select {
		case <-waiter:
		default:
		}
		select {
		case waiter <- ev:
		default:
		}
	}
}

func (b *Backend) registerActionWaiter(actionID string) <-chan RuntimeEvent {
	b.waitersMu.Lock()
	defer b.waitersMu.Unlock()
	ch := make(chan RuntimeEvent, 32)
	if b.runtimeEventsClosed {
		close(ch)
		return ch
	}
	b.waiters[actionID] = ch
	return ch
}

func (b *Backend) unregisterActionWaiter(actionID string) {
	b.waitersMu.Lock()
	delete(b.waiters, actionID)
	b.waitersMu.Unlock()
}

func (b *Backend) registerConsentMapping(consentID, actionID string) {
	if consentID == "" {
		return
	}
	b.waitersMu.Lock()
	b.consentWaiters[consentID] = actionID
	b.waitersMu.Unlock()
}

func (b *Backend) unregisterConsentMapping(consentID, actionID string) {
	b.waitersMu.Lock()
	if existing, ok := b.consentWaiters[consentID]; ok && existing == actionID {
		delete(b.consentWaiters, consentID)
	}
	b.waitersMu.Unlock()
}

func (b *Backend) runtimeEventsUnavailable() *AgentError {
	b.waitersMu.Lock()
	defer b.waitersMu.Unlock()
	if b.runtimeEventsErr != nil {
		return &AgentError{Code: b.runtimeEventsErr.Code, Message: b.runtimeEventsErr.Message}
	}
	if b.runtimeEventsClosed {
		return newAgentError(CodeRuntimeEventError, "runtime event stream closed")
	}
	if !b.runtimeEventsStarted {
		return newAgentError(CodeRuntimeEventError, "runtime event stream is not subscribed")
	}
	return nil
}

func (b *Backend) requestCancelAction(actionID, reason string) {
	if actionID == "" || b.opts.Adapter == nil {
		return
	}
	timeout := b.opts.ActionCancelTimeout
	adapter := b.opts.Adapter
	b.cancelWG.Add(1)
	go func() {
		defer b.cancelWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = adapter.CancelAction(ctx, actionID, reason)
	}()
}

// sealObservationHistory snapshots the previous accepted, non-stale current
// observation into a compact history item before a context rebuild replaces
// latestObs/currentPush. Historical observations are history only: providers
// never treat them as the current observation, target snapshot or frame.
func (b *Backend) sealObservationHistory(items []ContextItem, prev *Observation, currentPush *ContextItem) []ContextItem {
	if prev == nil || prev.Stale {
		return items
	}
	if prev.SnapshotID != "" {
		for _, existing := range items {
			if existing.Kind == ContextObservationHistory && existing.Observation != nil && existing.Observation.SnapshotID == prev.SnapshotID {
				return items
			}
		}
	}
	historyObs := cloneObservationForHistory(prev)
	item := ContextItem{Kind: ContextObservationHistory, Observation: &historyObs}
	var imageRef *ImageRef
	if currentPush != nil {
		for i := len(currentPush.Images) - 1; i >= 0; i-- {
			ref := currentPush.Images[i]
			if ref.Stale || len(ref.Data) == 0 {
				continue
			}
			copied := cloneImageRefForHistory(ref)
			imageRef = &copied
			break
		}
	}
	if imageRef == nil && prev.Image != nil && !prev.Image.Stale && len(prev.Image.Data) > 0 {
		copied := cloneImageRefForHistory(*prev.Image)
		imageRef = &copied
	}
	if imageRef != nil {
		item.Images = []ImageRef{*imageRef}
	}
	items = appendContextItem(items, item, b.opts.MaxContextItems)
	return trimObservationHistory(items, b.opts.MaxObservationHistory, maxObservationHistoryImageBytes)
}

func trimObservationHistory(items []ContextItem, maxItems int, maxImageBytes int) []ContextItem {
	for {
		historyIndices := make([]int, 0)
		totalBytes := 0
		for i, item := range items {
			if item.Kind != ContextObservationHistory {
				continue
			}
			historyIndices = append(historyIndices, i)
			for _, ref := range item.Images {
				totalBytes += len(ref.Data)
			}
		}
		if len(historyIndices) == 0 {
			return items
		}
		if (maxItems > 0 && len(historyIndices) > maxItems) || (maxImageBytes > 0 && totalBytes > maxImageBytes) {
			removeAt := historyIndices[0]
			copied := make([]ContextItem, 0, len(items)-1)
			copied = append(copied, items[:removeAt]...)
			copied = append(copied, items[removeAt+1:]...)
			items = copied
			continue
		}
		return items
	}
}

// applyObservationSummary stores the model's brief screenshot description on
// the current observation (both the latest pointer and its context entry) so
// the sealed history item and the next observation clone retain it.
func applyObservationSummary(history []ContextItem, latest *Observation, summary string) {
	if summary == "" {
		return
	}
	if latest != nil {
		latest.Summary = summary
	}
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Kind == ContextObservation && history[i].Observation != nil {
			history[i].Observation.Summary = summary
			return
		}
	}
}

// fallbackObservationSummary builds a minimal non-image summary from the
// current observation's desktop metadata when the model did not include one.
func fallbackObservationSummary(obs *Observation) string {
	if obs == nil || obs.Desktop == nil || obs.Desktop.ForegroundWindow == nil {
		return ""
	}
	fg := obs.Desktop.ForegroundWindow
	title := strings.TrimSpace(fg.WindowTitle)
	process := strings.TrimSpace(fg.ProcessName)
	switch {
	case title != "" && process != "":
		return fmt.Sprintf("Foreground window: %s (%s).", title, process)
	case title != "":
		return fmt.Sprintf("Foreground window: %s.", title)
	case process != "":
		return fmt.Sprintf("Foreground window process: %s.", process)
	default:
		return ""
	}
}

func cloneObservationForHistory(obs *Observation) Observation {
	copied := *obs
	copied.Image = nil
	copied.Elements = nil
	copied.Text = boundRunes(obs.Text, observationHistoryTextRunes)
	copied.Summary = boundRunes(obs.Summary, MaxObservationSummaryRunes)
	if obs.Desktop != nil {
		copied.Desktop = cloneObservationDesktopForHistory(obs.Desktop)
	}
	return copied
}

func cloneObservationDesktopForHistory(in *ObservationDesktop) *ObservationDesktop {
	copied := *in
	if in.ForegroundWindow != nil {
		fw := cloneObservationWindowForHistory(*in.ForegroundWindow)
		copied.ForegroundWindow = &fw
	} else {
		copied.ForegroundWindow = nil
	}
	if in.Windows != nil {
		copied.Windows = make([]ObservationWindow, len(in.Windows))
		for i, win := range in.Windows {
			copied.Windows[i] = cloneObservationWindowForHistory(win)
		}
	}
	copied.TaskbarWindowIDs = append([]int64(nil), in.TaskbarWindowIDs...)
	copied.StartMenuWindowIDs = append([]int64(nil), in.StartMenuWindowIDs...)
	copied.DesktopWindowIDs = append([]int64(nil), in.DesktopWindowIDs...)
	copied.Limitations = append([]string(nil), in.Limitations...)
	return &copied
}

func cloneObservationWindowForHistory(in ObservationWindow) ObservationWindow {
	copied := in
	if in.Bounds != nil {
		bounds := *in.Bounds
		copied.Bounds = &bounds
	}
	return copied
}

func cloneImageRefForHistory(ref ImageRef) ImageRef {
	copied := ref
	if len(ref.Data) > 0 {
		copied.Data = append([]byte(nil), ref.Data...)
	}
	if ref.HistoryDegradedReasons != nil {
		copied.HistoryDegradedReasons = append([]string(nil), ref.HistoryDegradedReasons...)
	}
	return copied
}

func boundRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

func appendContextItem(items []ContextItem, item ContextItem, max int) []ContextItem {
	items = append(items, item)
	if max > 0 && len(items) > max {
		trimmed := items[len(items)-max:]
		copied := make([]ContextItem, len(trimmed))
		copy(copied, trimmed)
		items = copied
	}
	return items
}

// appendObservationContextItem keeps only the latest observation in the
// provider context. Older observations carry stale snapshotIds and can grow
// the prompt by tens of thousands of tokens per step; action/result history
// and explicit image requests are retained separately.
func appendObservationContextItem(items []ContextItem, item ContextItem, max int) []ContextItem {
	filtered := make([]ContextItem, 0, len(items)+1)
	for _, existing := range items {
		if existing.Kind == ContextObservation {
			continue
		}
		filtered = append(filtered, existing)
	}
	return appendContextItem(filtered, item, max)
}

// appendExplicitImagesContextItem keeps only the most recent explicit
// ContextImages batch in history; older image batches are replaced instead of
// accumulating across provider steps.
func appendExplicitImagesContextItem(items []ContextItem, item ContextItem, max int) []ContextItem {
	return appendContextItem(clearContextImagesHistory(items), item, max)
}

// clearContextImagesHistory drops explicit image batches once an action
// triggers a fresh observation.
func clearContextImagesHistory(items []ContextItem) []ContextItem {
	filtered := make([]ContextItem, 0, len(items))
	for _, existing := range items {
		if existing.Kind == ContextImages {
			continue
		}
		filtered = append(filtered, existing)
	}
	return filtered
}

func addSensitive(list []string, s string) []string {
	if strings.TrimSpace(s) == "" || len(list) >= maxSensitiveValues {
		return list
	}
	if len(s) > 4096 {
		s = BoundText(s, 4096)
	}
	for _, existing := range list {
		if existing == s {
			return list
		}
	}
	return append(list, s)
}

func addSensitiveAction(list []string, action Action) []string {
	list = addSensitiveValue(list, action.Target, 0)
	list = addSensitiveValue(list, action.Params, 0)
	return list
}

func addSensitiveValue(list []string, value any, depth int) []string {
	if depth > 8 || len(list) >= maxSensitiveValues {
		return list
	}
	switch v := value.(type) {
	case string:
		return addSensitive(list, v)
	case []string:
		for _, s := range v {
			list = addSensitive(list, s)
		}
	case []any:
		for _, item := range v {
			list = addSensitiveValue(list, item, depth+1)
		}
	case map[string]any:
		for _, item := range v {
			list = addSensitiveValue(list, item, depth+1)
		}
	}
	return list
}

func actionFingerprint(action Action) string {
	target := action.Target
	if target != nil {
		if _, hasSnapshot := target["snapshotId"]; hasSnapshot {
			// Fresh observations change target.snapshotId every step; ignore it
			// so repeated unchanged actions still match. Copy the map instead of
			// mutating it so the runtime still receives the current snapshot ID.
			copied := make(map[string]any, len(target)-1)
			for key, value := range target {
				if key == "snapshotId" {
					continue
				}
				copied[key] = value
			}
			if len(copied) == 0 {
				target = nil
			} else {
				target = copied
			}
		}
	}
	payload := struct {
		Type   ActionType     `json:"type"`
		Target map[string]any `json:"target,omitempty"`
		Params map[string]any `json:"params,omitempty"`
	}{Type: action.Type, Target: target, Params: action.Params}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Sprintf("%s|%v|%v", action.Type, target, action.Params)
	}
	return string(raw)
}
