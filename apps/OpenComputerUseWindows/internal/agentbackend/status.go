package agentbackend

import (
	"sync"
	"time"
)

// StatusSchemaVersion is the version stamped on StatusSnapshot and StatusEvent.
// Version 2 is an additive extension of version 1 adding the optional LLM
// streaming phase object (StatusSnapshot.LLM).
const StatusSchemaVersion = 2

// DefaultStatusEventInterval is the recommended low-frequency coalescing window
// (about 5 Hz) for status events. It is used unless EventOptions explicitly
// disables coalescing or selects another interval.
const DefaultStatusEventInterval = 200 * time.Millisecond

// State is the coarse, externally visible agent backend state. It never
// carries prompt, action, page or credential content.
type State string

const (
	StateUnconfigured     State = "unconfigured"
	StateUnavailable      State = "unavailable"
	StateIdle             State = "idle"
	StateThinking         State = "thinking"
	StateRequestingImages State = "requesting_images"
	StateActing           State = "acting"
	StateAwaitingConsent  State = "awaiting_consent"
	StatePaused           State = "paused"
	StateError            State = "error"
	StateDone             State = "done"
)

// TurnPolicy controls how a new user input is handled while a turn is active.
type TurnPolicy string

const (
	// TurnPolicyInterrupt cancels the active turn/generation/action and starts
	// a fresh turn immediately. It is the default.
	TurnPolicyInterrupt TurnPolicy = "interrupt"
	// TurnPolicyQueue waits for the active turn to reach a safe boundary and
	// then starts a fresh turn with the queued input.
	TurnPolicyQueue TurnPolicy = "queue"
)

// TurnStatus describes the lifecycle of the current or last turn.
type TurnStatus string

const (
	TurnStatusIdle       TurnStatus = "idle"
	TurnStatusRunning    TurnStatus = "running"
	TurnStatusCompleted  TurnStatus = "completed"
	TurnStatusCancelled  TurnStatus = "cancelled"
	TurnStatusSuperseded TurnStatus = "superseded"
	TurnStatusFailed     TurnStatus = "failed"
)

// TurnNotice is a fixed, non-sensitive hint about the latest turn/preemption
// decision.
type TurnNotice string

const (
	NoticeNone               TurnNotice = ""
	NoticeNewInputInterrupt  TurnNotice = "new_input_interrupt"
	NoticeNewInputQueued     TurnNotice = "new_input_queued"
	NoticeQueuedInputStarted TurnNotice = "queued_input_started"
	NoticeCancelled          TurnNotice = "cancelled"
	NoticeClosed             TurnNotice = "closed"
)

// Usage contains non-sensitive counters for the backend lifetime.
type Usage struct {
	TurnsStarted      uint64 `json:"turnsStarted"`
	TurnsCompleted    uint64 `json:"turnsCompleted"`
	TurnsCancelled    uint64 `json:"turnsCancelled"`
	TurnsSuperseded   uint64 `json:"turnsSuperseded"`
	TurnsFailed       uint64 `json:"turnsFailed"`
	ProviderSteps     uint64 `json:"providerSteps"`
	ImagesRequested   uint64 `json:"imagesRequested"`
	ImagesReceived    uint64 `json:"imagesReceived"`
	ActionsSubmitted  uint64 `json:"actionsSubmitted"`
	ConsentsRequested uint64 `json:"consentsRequested"`
	InputTokens       uint64 `json:"inputTokens"`
	OutputTokens      uint64 `json:"outputTokens"`
}

// StatusError is a bounded, redacted error summary safe for status surfaces.
type StatusError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// LLMStatusSchemaVersion is the version of the additive LLMStatus object.
const LLMStatusSchemaVersion = 1

// LLMStatus is the optional, session-local live phase of the current provider
// step. It only carries the safe phase enum, bounded sanitized thinking summary
// excerpt (only while PhaseThinking), sequence/order metadata and timestamp.
// It is never persisted or logged.
type LLMStatus struct {
	Version         int           `json:"version"`
	Phase           ProviderPhase `json:"phase"`
	TurnID          uint64        `json:"turnId,omitempty"`
	Step            int           `json:"step,omitempty"`
	Seq             uint64        `json:"seq,omitempty"`
	ThinkingSummary string        `json:"thinkingSummary,omitempty"`
	UpdatedAt       time.Time     `json:"updatedAt"`
}

// StatusSnapshot is the versioned, minimal agent status safe to expose to a
// status card or trusted host event stream. It never contains secrets, prompts,
// action text or page content.
type StatusSnapshot struct {
	Version          int          `json:"version"`
	Revision         uint64       `json:"revision"`
	State            State        `json:"state"`
	ModelDisplayName string       `json:"modelDisplayName,omitempty"`
	TurnID           uint64       `json:"turnId,omitempty"`
	TurnStatus       TurnStatus   `json:"turnStatus"`
	TurnPolicy       TurnPolicy   `json:"turnPolicy"`
	Notice           TurnNotice   `json:"notice,omitempty"`
	QueuedInputs     int          `json:"queuedInputs"`
	Usage            Usage        `json:"usage"`
	LastError        *StatusError `json:"lastError,omitempty"`
	LLM              *LLMStatus   `json:"llm,omitempty"`
	UpdatedAt        time.Time    `json:"updatedAt"`
}

// StatusEventKind classifies a StatusEvent.
type StatusEventKind string

const (
	EventSnapshot        StatusEventKind = "snapshot"
	EventTurnStarted     StatusEventKind = "turn_started"
	EventTurnPreempted   StatusEventKind = "turn_preempted"
	EventTurnQueued      StatusEventKind = "turn_queued"
	EventTurnCompleted   StatusEventKind = "turn_completed"
	EventTurnFailed      StatusEventKind = "turn_failed"
	EventTurnCancelled   StatusEventKind = "turn_cancelled"
	EventConsentRequired StatusEventKind = "consent_required"
	EventLLMPhase        StatusEventKind = "llm_phase"
	EventError           StatusEventKind = "error"
)

// StatusEvent is the low-frequency status stream item. It carries only a
// sanitized snapshot and a fixed notice/kind.
type StatusEvent struct {
	Version  int             `json:"version"`
	Kind     StatusEventKind `json:"kind"`
	Notice   TurnNotice      `json:"notice,omitempty"`
	Snapshot StatusSnapshot  `json:"snapshot"`
	At       time.Time       `json:"at"`
}

// EventOptions configures the status event stream.
type EventOptions struct {
	// Interval coalesces status events to at most one per interval. A
	// non-positive value selects DefaultStatusEventInterval unless
	// DisableCoalescing is true.
	Interval time.Duration
	// DisableCoalescing publishes without time-based coalescing (events may
	// still coalesce to the latest pending update under load).
	DisableCoalescing bool
	// Callback, if set, is invoked from the event broker goroutine with the
	// latest coalesced event. It should not block.
	Callback func(StatusEvent)
	// SubscriberBuffer sets the per-subscriber channel capacity. Values below 1
	// use 1. Delivery is non-blocking with latest-event semantics.
	SubscriberBuffer int
}

func statusNow() time.Time {
	return time.Now().UTC()
}

func cloneStatusSnapshot(in StatusSnapshot) StatusSnapshot {
	out := in
	if in.LastError != nil {
		errCopy := *in.LastError
		out.LastError = &errCopy
	}
	if in.LLM != nil {
		llmCopy := *in.LLM
		out.LLM = &llmCopy
	}
	return out
}

func statusErrorFromAgent(err *AgentError) *StatusError {
	if err == nil {
		return nil
	}
	return &StatusError{Code: string(err.Code), Message: err.Message}
}

// eventBroker serializes status events, coalesces bursts to the latest event
// and fans out non-blockingly to subscribers.
type eventBroker struct {
	interval time.Duration
	buffer   int
	callback func(StatusEvent)

	mu          sync.Mutex
	subscribers map[uint64]chan StatusEvent
	nextSubID   uint64
	pending     *StatusEvent
	closed      bool

	notify    chan struct{}
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func newEventBroker(interval time.Duration, buffer int, callback func(StatusEvent)) *eventBroker {
	if buffer < 1 {
		buffer = 1
	}
	b := &eventBroker{
		interval:    interval,
		buffer:      buffer,
		callback:    callback,
		subscribers: make(map[uint64]chan StatusEvent),
		notify:      make(chan struct{}, 1),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
	}
	go b.run()
	return b
}

func (b *eventBroker) publish(ev StatusEvent) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	evCopy := ev
	evCopy.Snapshot = cloneStatusSnapshot(ev.Snapshot)
	b.pending = &evCopy
	b.mu.Unlock()
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func (b *eventBroker) run() {
	defer close(b.done)
	var lastEmit time.Time
	for {
		select {
		case <-b.stop:
			b.shutdown()
			return
		case <-b.notify:
		}
		if b.interval > 0 {
			if wait := b.interval - time.Since(lastEmit); wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-b.stop:
					timer.Stop()
					b.shutdown()
					return
				case <-timer.C:
				}
			}
		}
		b.mu.Lock()
		ev := b.pending
		b.pending = nil
		b.mu.Unlock()
		if ev == nil {
			continue
		}
		lastEmit = time.Now()
		b.deliver(*ev)
	}
}

func sendLatest(ch chan StatusEvent, ev StatusEvent) {
	select {
	case ch <- ev:
		return
	default:
	}
	// Channel is full: drop the oldest queued item, then enqueue the newest.
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- ev:
	default:
	}
}

func (b *eventBroker) deliver(ev StatusEvent) {
	b.mu.Lock()
	for _, ch := range b.subscribers {
		sendLatest(ch, ev)
	}
	cb := b.callback
	b.mu.Unlock()
	if cb != nil {
		func() {
			defer func() { _ = recover() }()
			cb(ev)
		}()
	}
}

func (b *eventBroker) shutdown() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	b.pending = nil
	for id, ch := range b.subscribers {
		close(ch)
		delete(b.subscribers, id)
	}
	b.mu.Unlock()
}

func (b *eventBroker) subscribe() (<-chan StatusEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		ch := make(chan StatusEvent)
		close(ch)
		return ch, func() {}
	}
	b.nextSubID++
	id := b.nextSubID
	ch := make(chan StatusEvent, b.buffer)
	b.subscribers[id] = ch
	unsubscribe := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if existing, ok := b.subscribers[id]; ok {
			delete(b.subscribers, id)
			close(existing)
		}
	}
	return ch, unsubscribe
}

func (b *eventBroker) close() {
	b.closeOnce.Do(func() {
		close(b.stop)
	})
	<-b.done
}
