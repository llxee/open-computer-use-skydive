package input

import (
	"errors"
	"fmt"
	"sync"
)

// ControlState identifies who currently has input control.
type ControlState string

const (
	ControlNone  ControlState = "none"
	ControlAgent ControlState = "agent"
	ControlUser  ControlState = "user"
)

// ExecutionState is the execution state machine from 04-input-takeover.md.
type ExecutionState string

const (
	ExecutionIdle            ExecutionState = "idle"
	ExecutionRunning         ExecutionState = "running"
	ExecutionAwaitingConsent ExecutionState = "awaiting_consent"
	ExecutionPaused          ExecutionState = "paused"
)

// PauseReason explains why execution is paused.
type PauseReason string

const (
	PauseReasonNone          PauseReason = ""
	PauseReasonUserTakeover  PauseReason = "user_takeover"
	PauseReasonStop          PauseReason = "stop"
	PauseReasonConsentDenied PauseReason = "consent_denied"
	PauseReasonUserPause     PauseReason = "user_pause"
)

// StopSource identifies a unified stop entry (04 §2.4).
type StopSource string

const (
	StopSourceDoubleEsc   StopSource = "double_esc"
	StopSourceHotkey      StopSource = "hotkey"
	StopSourceStopPill    StopSource = "stop_pill"
	StopSourceControlStop StopSource = "control_stop"
)

// Valid reports whether s is a documented stop source.
func (s StopSource) Valid() bool {
	switch s {
	case StopSourceDoubleEsc, StopSourceHotkey, StopSourceStopPill, StopSourceControlStop:
		return true
	default:
		return false
	}
}

// Controller event types.
const (
	EventControlAttach      = "control.attach"
	EventTakeover           = "input.takeover"
	EventStop               = "input.stop"
	EventPause              = "control.pause"
	EventResume             = "control.resume"
	EventMediaPause         = "media.pause"
	EventMediaResume        = "media.resume"
	EventConsentRequested   = "consent.requested"
	EventConsentInvalidated = "consent.invalidated"
	EventConsentResolved    = "consent.resolved"
	EventActionQueued       = "action.queued"
	EventActionStarted      = "action.started"
	EventActionCompleted    = "action.completed"
	EventActionInterrupted  = "action.interrupted"
	EventExecutionIdle      = "execution.idle"
)

// Sentinel errors returned by controller policy methods.
var (
	ErrInvalidStopSource   = errors.New("input: invalid stop source")
	ErrNotAttached         = errors.New("input: control is not attached")
	ErrNotPaused           = errors.New("input: execution is not paused")
	ErrCommandIDRequired   = errors.New("input: commandId is required")
	ErrEpochMismatch       = errors.New("input: expected epoch mismatch")
	ErrObservationRequired = errors.New("input: fresh observation required")
	ErrObservationMismatch = errors.New("input: resume observation is stale")
	ErrObservationInvalid  = errors.New("input: observation snapshot id is required")
	ErrActionInFlight      = errors.New("input: interrupted action boundary not resolved")
	ErrNotAgentControl     = errors.New("input: control is not agent")
	ErrExecutionState      = errors.New("input: execution state does not allow operation")
	ErrActionInvalid       = errors.New("input: action id is required")
	ErrConsentPending      = errors.New("input: consent already pending")
	ErrConsentInvalid      = errors.New("input: consent id is required")
	ErrConsentStale        = errors.New("input: consent is not pending")
)

// ControllerOptions configures the Core-side policy. Pointer booleans nil
// select documented defaults (media.pauseOnTakeover=true, stop/pause also
// pause media=true); MediaResumeOnResume defaults false so media is not
// auto-resumed on control.resume unless configured.
type ControllerOptions struct {
	MediaPauseOnTakeover *bool
	MediaPauseOnStop     *bool
	MediaResumeOnResume  bool
	ClassifierConfig     *ClassifierConfig
	// ReleaseAttempt is an optional physical release callback forwarded to
	// HeldInputRegistry.ReleaseAllWith on pause/takeover/stop. A nil callback
	// treats every release as successful; an error keeps the lease active and
	// reports it in Transition.Failed or Transition.Unknown
	// (ErrUnknownReleaseState).
	ReleaseAttempt func(HeldLease) error
}

type controllerPolicy struct {
	mediaPauseOnTakeover bool
	mediaPauseOnStop     bool
	mediaResumeOnResume  bool
	releaseAttempt       func(HeldLease) error
}

func resolveControllerOptions(opts ControllerOptions) (controllerPolicy, ClassifierConfig) {
	policy := controllerPolicy{
		mediaPauseOnTakeover: true,
		mediaPauseOnStop:     true,
		mediaResumeOnResume:  opts.MediaResumeOnResume,
		releaseAttempt:       opts.ReleaseAttempt,
	}
	if opts.MediaPauseOnTakeover != nil {
		policy.mediaPauseOnTakeover = *opts.MediaPauseOnTakeover
	}
	if opts.MediaPauseOnStop != nil {
		policy.mediaPauseOnStop = *opts.MediaPauseOnStop
	}
	var cfg ClassifierConfig
	if opts.ClassifierConfig != nil {
		cfg = *opts.ClassifierConfig
	}
	return policy, cfg
}

// TakeoverEvent is the input.takeover event accepted by the controller.
// HelperReleased/Failed/Unknown carry helper-reported lease IDs for merging
// into diagnostics; the authoritative logical releases come from the registry.
type TakeoverEvent struct {
	TimestampUs    int64    `json:"timestampUs"`
	Detector       string   `json:"detector,omitempty"`
	Code           int      `json:"code,omitempty"`
	HelperReleased []string `json:"released,omitempty"`
	HelperFailed   []string `json:"failed,omitempty"`
	HelperUnknown  []string `json:"unknown,omitempty"`
}

// ResumeRequest is the explicit control.resume command from 04 §2.3. It must
// carry a commandId and the current expectedEpoch. ObservationID, when set,
// must match the latest fresh observation captured after the pause.
type ResumeRequest struct {
	CommandID     string `json:"commandId"`
	ExpectedEpoch uint64 `json:"expectedEpoch"`
	ObservationID string `json:"observationId,omitempty"`
}

// ControllerEvent is emitted for state transitions and diagnostics.
type ControllerEvent struct {
	Type                string         `json:"type"`
	Revision            uint64         `json:"revision"`
	Epoch               uint64         `json:"epoch"`
	NowUs               int64          `json:"timestampUs"`
	Control             ControlState   `json:"control"`
	Execution           ExecutionState `json:"execution"`
	PauseReason         PauseReason    `json:"pauseReason,omitempty"`
	Source              string         `json:"source,omitempty"`
	Detector            string         `json:"detector,omitempty"`
	ActionID            string         `json:"actionId,omitempty"`
	ConsentID           string         `json:"consentId,omitempty"`
	ConsentDecision     string         `json:"consentDecision,omitempty"`
	CommandID           string         `json:"commandId,omitempty"`
	LeaseIDs            []string       `json:"leaseIds,omitempty"`
	MediaPauseRequested bool           `json:"mediaPauseRequested,omitempty"`
	MediaResumed        bool           `json:"mediaResumed,omitempty"`
}

// Transition is returned by state-changing controller methods.
type Transition struct {
	Accepted             bool               `json:"accepted"`
	Event                ControllerEvent    `json:"event"`
	Events               []ControllerEvent  `json:"events,omitempty"`
	Snapshot             ControllerSnapshot `json:"snapshot"`
	Released             []HeldLease        `json:"released,omitempty"`
	Failed               []HeldLease        `json:"failed,omitempty"`
	Unknown              []HeldLease        `json:"unknown,omitempty"`
	CancelledPending     []string           `json:"cancelledPending,omitempty"`
	InterruptedAction    string             `json:"interruptedAction,omitempty"`
	InvalidatedConsentID string             `json:"invalidatedConsentId,omitempty"`
	MediaPauseRequested  bool               `json:"mediaPauseRequested,omitempty"`
	MediaResumed         bool               `json:"mediaResumed,omitempty"`
	HelperReleased       []string           `json:"helperReleased,omitempty"`
	HelperFailed         []string           `json:"helperFailed,omitempty"`
	HelperUnknown        []string           `json:"helperUnknown,omitempty"`
}

// ActionBoundaryResult reports the outcome of OnActionBoundary.
type ActionBoundaryResult struct {
	ActionID             string             `json:"actionId,omitempty"`
	Completed            bool               `json:"completed"`
	Interrupted          bool               `json:"interrupted"`
	Stale                bool               `json:"stale,omitempty"`
	InvalidatedConsentID string             `json:"invalidatedConsentId,omitempty"`
	NextActionID         string             `json:"nextActionId,omitempty"`
	Revision             uint64             `json:"revision"`
	Events               []ControllerEvent  `json:"events,omitempty"`
	Snapshot             ControllerSnapshot `json:"snapshot"`
}

// ActivityOutcome is returned by OnActivity, combining pure classification
// with the controller transition (if any) it caused.
type ActivityOutcome struct {
	Classification Classification `json:"classification"`
	Suppressed     bool           `json:"suppressed,omitempty"`
	SuppressReason string         `json:"suppressReason,omitempty"`
	Transition     Transition     `json:"transition"`
}

// ControllerSnapshot is a point-in-time view of the controller state.
type ControllerSnapshot struct {
	Control                ControlState   `json:"control"`
	Execution              ExecutionState `json:"execution"`
	PauseReason            PauseReason    `json:"pauseReason,omitempty"`
	Epoch                  uint64         `json:"epoch"`
	Revision               uint64         `json:"revision"`
	PendingConsentID       string         `json:"pendingConsentId,omitempty"`
	RunningActionID        string         `json:"runningActionId,omitempty"`
	PendingActions         []string       `json:"pendingActions,omitempty"`
	FreshObservationID     string         `json:"freshObservationId,omitempty"`
	FreshObservationAtUs   int64          `json:"freshObservationAtUs,omitempty"`
	ObservationRequired    bool           `json:"observationRequired"`
	MediaPaused            bool           `json:"mediaPaused"`
	MediaPauseOnTakeover   bool           `json:"mediaPauseOnTakeover"`
	MediaPauseOnStop       bool           `json:"mediaPauseOnStop"`
	MediaResumeOnResume    bool           `json:"mediaResumeOnResume"`
	RegularTakeoverAllowed bool           `json:"regularTakeoverAllowed"`
}

type controllerEventListener struct {
	id uint64
	fn func(ControllerEvent)
}

// Controller is the Core-side InputController state machine. It owns a
// HeldInputRegistry, a pure Classifier and policy state. It never calls
// SendInput/helper/UI directly. All methods are concurrency-safe; listener
// callbacks are invoked outside internal locks.
type Controller struct {
	mu sync.Mutex

	registry   *HeldInputRegistry
	classifier *Classifier
	policy     controllerPolicy

	control     ControlState
	execution   ExecutionState
	pauseReason PauseReason
	epoch       uint64
	revision    uint64

	pendingConsentID     string
	preConsentExecution  ExecutionState
	runningActionID      string
	pendingActions       []string
	freshObservationID   string
	freshObservationAtUs int64
	observationRequired  bool
	mediaPaused          bool

	listenersMu    sync.Mutex
	eventListeners []controllerEventListener
	nextListenerID uint64
}

// NewController creates a controller with the given registry (or a new one if
// nil). Initial control is none/idle; call Attach before accepting session
// work.
func NewController(registry *HeldInputRegistry, opts ControllerOptions) *Controller {
	if registry == nil {
		registry = NewHeldInputRegistry()
	}
	policy, classifierCfg := resolveControllerOptions(opts)
	return &Controller{
		registry:   registry,
		classifier: NewClassifier(classifierCfg),
		policy:     policy,
		control:    ControlNone,
		execution:  ExecutionIdle,
	}
}

// Registry returns the controller's held-input registry.
func (c *Controller) Registry() *HeldInputRegistry {
	return c.registry
}

// Classifier returns the controller's classifier (for configuration/reset by
// the integration layer).
func (c *Controller) Classifier() *Classifier {
	return c.classifier
}

// OnEvent registers a listener for emitted controller events. The returned
// function unsubscribes and is safe to call multiple times.
func (c *Controller) OnEvent(fn func(ControllerEvent)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	c.listenersMu.Lock()
	c.nextListenerID++
	id := c.nextListenerID
	c.eventListeners = append(c.eventListeners, controllerEventListener{id: id, fn: fn})
	c.listenersMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			c.listenersMu.Lock()
			defer c.listenersMu.Unlock()
			for i := range c.eventListeners {
				if c.eventListeners[i].id == id {
					c.eventListeners = append(c.eventListeners[:i], c.eventListeners[i+1:]...)
					break
				}
			}
		})
	}
}

func (c *Controller) dispatch(events []ControllerEvent) {
	if len(events) == 0 {
		return
	}
	c.listenersMu.Lock()
	fns := make([]func(ControllerEvent), len(c.eventListeners))
	for i, l := range c.eventListeners {
		fns[i] = l.fn
	}
	c.listenersMu.Unlock()
	for _, ev := range events {
		for _, fn := range fns {
			fn(ev)
		}
	}
}

// Snapshot returns a point-in-time controller snapshot.
func (c *Controller) Snapshot() ControllerSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

// RegularTakeoverAllowed reports whether regular physical activity may trigger
// takeover now. It is false when detached (control=none) or while
// execution=awaiting_consent (04 §2.3: user interaction with a consent panel is
// not a takeover); stop entries remain effective in those states.
func (c *Controller) RegularTakeoverAllowed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.regularTakeoverAllowedLocked()
}

func (c *Controller) regularTakeoverAllowedLocked() bool {
	return c.control == ControlAgent && c.execution != ExecutionAwaitingConsent
}

// Attach transitions a detached controller (control=none) to control=agent,
// execution=idle, advancing epoch and revision. It requires a fresh
// observation before actions are accepted.
func (c *Controller) Attach(nowUs int64) Transition {
	c.mu.Lock()
	if c.control != ControlNone {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Accepted: false, Snapshot: snap}
	}
	c.control = ControlAgent
	c.execution = ExecutionIdle
	c.pauseReason = PauseReasonNone
	c.observationRequired = true
	c.freshObservationID = ""
	c.freshObservationAtUs = 0
	c.epoch++
	c.revision++
	ev := c.newEventLocked(EventControlAttach, nowUs)
	c.classifier.Reset()
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch([]ControllerEvent{ev})
	return Transition{Accepted: true, Event: ev, Events: []ControllerEvent{ev}, Snapshot: snap}
}

// RecordObservation records a fresh observe/snapshot captured after the last
// pause/takeover/stop/attach. Resume requires such an observation, and actions
// after resume must reference the new snapshot.
func (c *Controller) RecordObservation(snapshotID string, nowUs int64) error {
	if snapshotID == "" {
		return fmt.Errorf("%w: snapshotId is required", ErrObservationInvalid)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.control == ControlNone {
		return ErrNotAttached
	}
	c.freshObservationID = snapshotID
	c.freshObservationAtUs = nowUs
	c.observationRequired = false
	return nil
}

// OnTakeover applies an input.takeover event: releases all held leases in
// documented order, sets control=user and execution=paused with
// pauseReason=user_takeover, cancels queued actions, marks a running action
// interrupted, invalidates any pending consent, requires a fresh observation,
// applies media.pauseOnTakeover and increments revision without changing
// epoch. It emits input.takeover plus consent.invalidated/media.pause events
// as applicable. Events while detached are ignored (Accepted=false).
func (c *Controller) OnTakeover(event TakeoverEvent, nowUs int64) Transition {
	c.mu.Lock()
	if c.control == ControlNone {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Accepted: false, Snapshot: snap}
	}
	tr := c.buildTakeoverLocked(event, nowUs)
	c.mu.Unlock()
	c.dispatch(tr.Events)
	return tr
}

func (c *Controller) buildTakeoverLocked(event TakeoverEvent, nowUs int64) Transition {
	detector := event.Detector
	if detector == "" {
		detector = "physical_input"
	}
	out := c.pauseLocked(PauseReasonUserTakeover, EventTakeover, detector, detector, nowUs, c.policy.mediaPauseOnTakeover)
	// Do not reset the classifier here: the first Esc of a double-Esc stop
	// triggers regular takeover, and its pending Esc state must survive so the
	// second Esc still reaches Stop. Non-Esc triggers already clear movement
	// state, and Stop/Pause/Resume/Attach/consent-denial explicitly Reset.
	snap := c.snapshotLocked()
	tr := transitionFromPause(out, snap)
	tr.HelperReleased = cloneStrings(event.HelperReleased)
	tr.HelperFailed = cloneStrings(event.HelperFailed)
	tr.HelperUnknown = cloneStrings(event.HelperUnknown)
	return tr
}

// OnStop applies the unified stop entry: release all held leases in documented
// order, invalidate pending consent, cancel queued actions, mark a running
// action interrupted, set control=user, execution=paused with
// pauseReason=stop, require a fresh observation, apply MediaPauseOnStop, and
// increment revision without changing epoch. It does not end the session.
func (c *Controller) OnStop(source StopSource, nowUs int64) (Transition, error) {
	if !source.Valid() {
		return Transition{}, fmt.Errorf("%w: %q", ErrInvalidStopSource, source)
	}
	c.mu.Lock()
	if c.control == ControlNone {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Accepted: false, Snapshot: snap}, nil
	}
	out := c.pauseLocked(PauseReasonStop, EventStop, string(source), "", nowUs, c.policy.mediaPauseOnStop)
	c.classifier.Reset()
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch(out.events)
	return transitionFromPause(out, snap), nil
}

// OnControlStop is the command-path equivalent of OnStop with
// source=control_stop.
func (c *Controller) OnControlStop(nowUs int64) Transition {
	tr, _ := c.OnStop(StopSourceControlStop, nowUs)
	return tr
}

// OnControlPause is the command-path control.pause: same cancellation,
// consent invalidation, held-input release and pause behavior as stop, with
// pauseReason=user_pause and event control.pause.
func (c *Controller) OnControlPause(nowUs int64) Transition {
	c.mu.Lock()
	if c.control == ControlNone {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Accepted: false, Snapshot: snap}
	}
	out := c.pauseLocked(PauseReasonUserPause, EventPause, "control_pause", "", nowUs, c.policy.mediaPauseOnStop)
	c.classifier.Reset()
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch(out.events)
	return transitionFromPause(out, snap)
}

type pauseOutcome struct {
	primary              ControllerEvent
	events               []ControllerEvent
	released             []HeldLease
	failed               []HeldLease
	unknown              []HeldLease
	cancelledPending     []string
	interruptedAction    string
	invalidatedConsentID string
	mediaPauseRequested  bool
}

// pauseLocked applies the common pause transition. Caller must hold c.mu.
func (c *Controller) pauseLocked(reason PauseReason, eventType, source, detector string, nowUs int64, pauseMedia bool) pauseOutcome {
	var out pauseOutcome

	out.invalidatedConsentID = c.pendingConsentID
	c.pendingConsentID = ""
	c.preConsentExecution = ""

	out.cancelledPending = cloneStrings(c.pendingActions)
	c.pendingActions = nil

	if c.runningActionID != "" {
		out.interruptedAction = c.runningActionID
		// runningActionID stays set until OnActionBoundary acknowledges the
		// interrupted action; Resume refuses to proceed until then.
	}

	c.control = ControlUser
	c.execution = ExecutionPaused
	c.pauseReason = reason
	c.observationRequired = true
	c.freshObservationID = ""
	c.freshObservationAtUs = 0

	mediaWasPaused := c.mediaPaused
	if pauseMedia {
		c.mediaPaused = true
		out.mediaPauseRequested = true
	}

	rel := c.registry.ReleaseAllWith(c.policy.releaseAttempt)
	out.released = rel.Released
	out.failed = rel.Failed
	out.unknown = rel.Unknown

	c.revision++

	primary := c.newEventLocked(eventType, nowUs)
	primary.Source = source
	primary.Detector = detector
	primary.PauseReason = reason
	primary.MediaPauseRequested = out.mediaPauseRequested
	primary.LeaseIDs = leaseIDs(out.released)

	secondary := make([]ControllerEvent, 0, 2)
	if out.invalidatedConsentID != "" {
		ev := c.newEventLocked(EventConsentInvalidated, nowUs)
		ev.ConsentID = out.invalidatedConsentID
		secondary = append(secondary, ev)
	}
	if out.mediaPauseRequested && !mediaWasPaused {
		ev := c.newEventLocked(EventMediaPause, nowUs)
		ev.MediaPauseRequested = true
		secondary = append(secondary, ev)
	}

	events := make([]ControllerEvent, 0, 1+len(secondary))
	events = append(events, primary)
	events = append(events, secondary...)
	out.primary = primary
	out.events = events
	return out
}

func transitionFromPause(out pauseOutcome, snap ControllerSnapshot) Transition {
	return Transition{
		Accepted:             true,
		Event:                out.primary,
		Events:               out.events,
		Snapshot:             snap,
		Released:             out.released,
		Failed:               out.failed,
		Unknown:              out.unknown,
		CancelledPending:     out.cancelledPending,
		InterruptedAction:    out.interruptedAction,
		InvalidatedConsentID: out.invalidatedConsentID,
		MediaPauseRequested:  out.mediaPauseRequested,
	}
}

// Resume applies an explicit control.resume command. It succeeds only when
// paused, when commandId is non-empty, when expectedEpoch equals the current
// epoch, when no interrupted action boundary is still outstanding, and when a
// fresh observation was recorded after the pause (ObservationID, if supplied,
// must match it). On success: control=agent, execution=idle, pauseReason is
// cleared, epoch and revision advance, and queued/interrupted actions are NOT
// replayed. Media stays paused unless MediaResumeOnResume is enabled.
func (c *Controller) Resume(req ResumeRequest, nowUs int64) (Transition, error) {
	c.mu.Lock()
	if c.control == ControlNone {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, ErrNotAttached
	}
	if c.control != ControlUser || c.execution != ExecutionPaused {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, fmt.Errorf("%w: control=%s execution=%s", ErrNotPaused, c.control, c.execution)
	}
	if req.CommandID == "" {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, ErrCommandIDRequired
	}
	if req.ExpectedEpoch != c.epoch {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, fmt.Errorf("%w: expected %d, current %d", ErrEpochMismatch, req.ExpectedEpoch, c.epoch)
	}
	if c.observationRequired || c.freshObservationID == "" {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, ErrObservationRequired
	}
	if req.ObservationID != "" && req.ObservationID != c.freshObservationID {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, fmt.Errorf("%w: got %q, latest %q", ErrObservationMismatch, req.ObservationID, c.freshObservationID)
	}
	if c.runningActionID != "" {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Snapshot: snap}, fmt.Errorf("%w: action %q", ErrActionInFlight, c.runningActionID)
	}

	c.control = ControlAgent
	c.execution = ExecutionIdle
	c.pauseReason = PauseReasonNone
	c.epoch++
	c.revision++
	c.observationRequired = false

	mediaResumed := false
	if c.policy.mediaResumeOnResume && c.mediaPaused {
		c.mediaPaused = false
		mediaResumed = true
	}

	primary := c.newEventLocked(EventResume, nowUs)
	primary.Source = "control_resume"
	primary.CommandID = req.CommandID
	primary.MediaResumed = mediaResumed
	events := []ControllerEvent{primary}
	if mediaResumed {
		ev := c.newEventLocked(EventMediaResume, nowUs)
		ev.MediaResumed = true
		events = append(events, ev)
	}
	c.classifier.Reset()
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch(events)
	return Transition{Accepted: true, Event: primary, Events: events, Snapshot: snap, MediaResumed: mediaResumed}, nil
}

// QueueAction queues an action for execution. It requires control=agent, a
// non-paused execution state and a fresh observation. When idle, the action
// starts immediately (execution=running); otherwise it is queued behind the
// running action. Pausing/takeover/stop cancels queued actions and they are
// never replayed automatically.
func (c *Controller) QueueAction(actionID string, nowUs int64) error {
	if actionID == "" {
		return fmt.Errorf("%w: actionId is required", ErrActionInvalid)
	}
	c.mu.Lock()
	if c.control != ControlAgent {
		c.mu.Unlock()
		return ErrNotAgentControl
	}
	if c.execution == ExecutionPaused || c.execution == ExecutionAwaitingConsent {
		err := fmt.Errorf("%w: execution=%s", ErrExecutionState, c.execution)
		c.mu.Unlock()
		return err
	}
	if c.observationRequired || c.freshObservationID == "" {
		c.mu.Unlock()
		return ErrObservationRequired
	}

	var ev ControllerEvent
	if c.execution == ExecutionIdle && c.runningActionID == "" {
		c.execution = ExecutionRunning
		c.runningActionID = actionID
		c.revision++
		ev = c.newEventLocked(EventActionStarted, nowUs)
		ev.ActionID = actionID
	} else {
		c.pendingActions = append(c.pendingActions, actionID)
		c.revision++
		ev = c.newEventLocked(EventActionQueued, nowUs)
		ev.ActionID = actionID
	}
	c.mu.Unlock()
	c.dispatch([]ControllerEvent{ev})
	return nil
}

// RequestConsent marks the current action as awaiting consent. It requires
// control=agent and no pending consent. Regular physical takeover is
// suppressed while awaiting consent, but stop entries and control.pause/stop
// still invalidate the pending consent immediately.
func (c *Controller) RequestConsent(consentID string, nowUs int64) error {
	if consentID == "" {
		return fmt.Errorf("%w: consentId is required", ErrConsentInvalid)
	}
	c.mu.Lock()
	if c.control != ControlAgent {
		c.mu.Unlock()
		return ErrNotAgentControl
	}
	if c.pendingConsentID != "" || c.execution == ExecutionAwaitingConsent {
		c.mu.Unlock()
		return ErrConsentPending
	}
	if c.execution != ExecutionRunning && c.execution != ExecutionIdle {
		err := fmt.Errorf("%w: execution=%s", ErrExecutionState, c.execution)
		c.mu.Unlock()
		return err
	}
	c.preConsentExecution = c.execution
	c.pendingConsentID = consentID
	c.execution = ExecutionAwaitingConsent
	c.revision++
	ev := c.newEventLocked(EventConsentRequested, nowUs)
	ev.ConsentID = consentID
	c.mu.Unlock()
	c.dispatch([]ControllerEvent{ev})
	return nil
}

// ResolveConsent resolves a pending consent request. A stale/mismatched
// consentID is rejected without changing state. Approval restores the previous
// execution state (running if an action was in flight, otherwise idle). Denial
// pauses with pauseReason=consent_denied, control=user, releases held inputs,
// cancels queued actions, marks the running action interrupted and requires a
// fresh observation. Denial is never treated as approval.
func (c *Controller) ResolveConsent(consentID string, approved bool, nowUs int64) (Transition, error) {
	c.mu.Lock()
	if c.control != ControlAgent || c.execution != ExecutionAwaitingConsent ||
		c.pendingConsentID == "" || c.pendingConsentID != consentID {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return Transition{Accepted: false, Snapshot: snap}, fmt.Errorf("%w: %q", ErrConsentStale, consentID)
	}
	if approved {
		c.pendingConsentID = ""
		target := c.preConsentExecution
		c.preConsentExecution = ""
		if target != ExecutionRunning || c.runningActionID == "" {
			target = ExecutionIdle
		}
		c.execution = target
		c.revision++
		ev := c.newEventLocked(EventConsentResolved, nowUs)
		ev.ConsentID = consentID
		ev.ConsentDecision = "approved"
		snap := c.snapshotLocked()
		c.mu.Unlock()
		c.dispatch([]ControllerEvent{ev})
		return Transition{Accepted: true, Event: ev, Events: []ControllerEvent{ev}, Snapshot: snap}, nil
	}

	c.pendingConsentID = ""
	c.preConsentExecution = ""
	out := c.pauseLocked(PauseReasonConsentDenied, EventConsentResolved, "consent_denied", "", nowUs, c.policy.mediaPauseOnStop)
	primary := out.primary
	primary.ConsentID = consentID
	primary.ConsentDecision = "denied"
	out.primary = primary
	out.events[0] = primary
	c.classifier.Reset()
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch(out.events)
	return transitionFromPause(out, snap), nil
}

// OnActionBoundary reports that the running action reached a completion or
// cancellation boundary. If the controller is paused or awaiting consent, the
// action is finalized as interrupted and execution stays paused (pending
// actions are never restarted). If control=agent and execution=running, the
// next queued action starts or execution returns to idle. Unknown/stale action
// IDs are ignored with Stale=true.
func (c *Controller) OnActionBoundary(actionID string, nowUs int64) ActionBoundaryResult {
	c.mu.Lock()
	if actionID == "" || c.runningActionID == "" || c.runningActionID != actionID {
		snap := c.snapshotLocked()
		c.mu.Unlock()
		return ActionBoundaryResult{Stale: true, Revision: snap.Revision, Snapshot: snap}
	}

	if c.control != ControlAgent || c.execution != ExecutionRunning {
		invalidatedConsentID := ""
		if c.execution == ExecutionAwaitingConsent && c.pendingConsentID != "" {
			invalidatedConsentID = c.pendingConsentID
			c.pendingConsentID = ""
			c.preConsentExecution = ""
		}
		c.runningActionID = ""
		if c.control == ControlAgent && c.execution == ExecutionAwaitingConsent {
			c.execution = ExecutionIdle
		}
		c.revision++
		secondary := make([]ControllerEvent, 0, 1)
		if invalidatedConsentID != "" {
			ev := c.newEventLocked(EventConsentInvalidated, nowUs)
			ev.ConsentID = invalidatedConsentID
			secondary = append(secondary, ev)
		}
		primary := c.newEventLocked(EventActionInterrupted, nowUs)
		primary.ActionID = actionID
		events := make([]ControllerEvent, 0, 1+len(secondary))
		events = append(events, primary)
		events = append(events, secondary...)
		snap := c.snapshotLocked()
		c.mu.Unlock()
		c.dispatch(events)
		return ActionBoundaryResult{
			ActionID:             actionID,
			Interrupted:          true,
			InvalidatedConsentID: invalidatedConsentID,
			Revision:             snap.Revision,
			Events:               events,
			Snapshot:             snap,
		}
	}

	c.runningActionID = ""
	nextActionID := ""
	if len(c.pendingActions) > 0 {
		nextActionID = c.pendingActions[0]
		c.pendingActions = c.pendingActions[1:]
		if len(c.pendingActions) == 0 {
			c.pendingActions = nil
		}
		c.runningActionID = nextActionID
	} else {
		c.execution = ExecutionIdle
	}
	c.revision++

	events := make([]ControllerEvent, 0, 3)
	completed := c.newEventLocked(EventActionCompleted, nowUs)
	completed.ActionID = actionID
	events = append(events, completed)
	if nextActionID != "" {
		started := c.newEventLocked(EventActionStarted, nowUs)
		started.ActionID = nextActionID
		events = append(events, started)
	} else {
		events = append(events, c.newEventLocked(EventExecutionIdle, nowUs))
	}
	snap := c.snapshotLocked()
	c.mu.Unlock()
	c.dispatch(events)
	return ActionBoundaryResult{
		ActionID:     actionID,
		Completed:    true,
		NextActionID: nextActionID,
		Revision:     snap.Revision,
		Events:       events,
		Snapshot:     snap,
	}
}

// OnActivity classifies a helper InputActivity and applies the resulting
// controller transition. Double-Esc stop is always applied (even while
// awaiting_consent or detached). Regular takeover is suppressed while
// detached, while execution=awaiting_consent, or when control is already user.
func (c *Controller) OnActivity(activity InputActivity, nowUs int64) ActivityOutcome {
	cls := c.classifier.Classify(activity, nowUs)
	if cls.Stop {
		tr, _ := c.OnStop(StopSourceDoubleEsc, nowUs)
		return ActivityOutcome{Classification: cls, Transition: tr}
	}
	if !cls.Takeover {
		return ActivityOutcome{Classification: cls}
	}

	c.mu.Lock()
	if c.control != ControlAgent || c.execution == ExecutionAwaitingConsent {
		reason := "control_not_agent"
		switch {
		case c.control == ControlNone:
			reason = "not_attached"
		case c.control == ControlAgent && c.execution == ExecutionAwaitingConsent:
			reason = "awaiting_consent"
		}
		c.mu.Unlock()
		return ActivityOutcome{Classification: cls, Suppressed: true, SuppressReason: reason}
	}
	detector := string(cls.Trigger)
	if detector == "" {
		detector = "physical_input"
	}
	tr := c.buildTakeoverLocked(TakeoverEvent{TimestampUs: activity.TimestampUs, Detector: detector, Code: activity.Code}, nowUs)
	c.mu.Unlock()
	c.dispatch(tr.Events)
	return ActivityOutcome{Classification: cls, Transition: tr}
}

func (c *Controller) snapshotLocked() ControllerSnapshot {
	return ControllerSnapshot{
		Control:                c.control,
		Execution:              c.execution,
		PauseReason:            c.pauseReason,
		Epoch:                  c.epoch,
		Revision:               c.revision,
		PendingConsentID:       c.pendingConsentID,
		RunningActionID:        c.runningActionID,
		PendingActions:         cloneStrings(c.pendingActions),
		FreshObservationID:     c.freshObservationID,
		FreshObservationAtUs:   c.freshObservationAtUs,
		ObservationRequired:    c.observationRequired,
		MediaPaused:            c.mediaPaused,
		MediaPauseOnTakeover:   c.policy.mediaPauseOnTakeover,
		MediaPauseOnStop:       c.policy.mediaPauseOnStop,
		MediaResumeOnResume:    c.policy.mediaResumeOnResume,
		RegularTakeoverAllowed: c.regularTakeoverAllowedLocked(),
	}
}

func (c *Controller) newEventLocked(eventType string, nowUs int64) ControllerEvent {
	return ControllerEvent{
		Type:        eventType,
		Revision:    c.revision,
		Epoch:       c.epoch,
		NowUs:       nowUs,
		Control:     c.control,
		Execution:   c.execution,
		PauseReason: c.pauseReason,
	}
}

func leaseIDs(leases []HeldLease) []string {
	if len(leases) == 0 {
		return nil
	}
	ids := make([]string, len(leases))
	for i, lease := range leases {
		ids[i] = lease.LeaseID
	}
	return ids
}
