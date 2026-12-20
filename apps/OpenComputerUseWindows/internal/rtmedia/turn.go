package rtmedia

import (
	"fmt"
	"sync"
)

// TurnPolicy selects how new user input is handled while a model turn is
// busy. The proposed default is interrupt.
type TurnPolicy string

const (
	// TurnPolicyInterrupt immediately cancels the active turn and starts a new
	// turn. Pending confirmations/challenges are invalidated, queued inputs are
	// dropped, and actions are not replayed automatically.
	TurnPolicyInterrupt TurnPolicy = "interrupt"
	// TurnPolicyQueue waits until the active turn reaches a safe boundary
	// (EndTurn) before starting the queued input's new turn.
	TurnPolicyQueue TurnPolicy = "queue"
)

// Valid reports whether p is a supported turn policy.
func (p TurnPolicy) Valid() bool {
	return p == TurnPolicyInterrupt || p == TurnPolicyQueue
}

// PullKind identifies an explicit image pull request type.
type PullKind string

const (
	// PullKindLatest requests the newest buffered frame.
	PullKindLatest PullKind = "latest"
	// PullKindLastN requests the most recent Count frames.
	PullKindLastN PullKind = "lastN"
	// PullKindSince requests frames with FrameID > SinceFrameID, capped to Max.
	PullKindSince PullKind = "since"
	// PullKindWindow requests frames from a bounded historical time window
	// relative to the newest buffered frame's CapturedAtUs.
	PullKindWindow PullKind = "window"
)

// PullRequest is an explicit, closed-schema request for buffered images.
// Images are only ever returned in response to a valid PullRequest; there is
// no push/automatic delivery path.
type PullRequest struct {
	Kind         PullKind `json:"kind"`
	Count        int      `json:"count,omitempty"`
	SinceFrameID uint64   `json:"sinceFrameId,omitempty"`
	Max          int      `json:"max,omitempty"`
	// MaxBytes optionally caps the total encoded payload bytes returned. When
	// positive, only the most recent frames that fit are returned and
	// Truncated is set if any candidate frame was excluded.
	MaxBytes int `json:"maxBytes,omitempty"`
	// WindowMs/EndMs/MaxFrames are only valid for PullKindWindow.
	WindowMs  int `json:"windowMs,omitempty"`
	EndMs     int `json:"endMs,omitempty"`
	MaxFrames int `json:"maxFrames,omitempty"`
}

// Validate enforces the closed schema for each request kind.
func (r PullRequest) Validate() error {
	switch r.Kind {
	case PullKindLatest:
		if r.Count != 0 || r.SinceFrameID != 0 || r.Max != 0 || r.WindowMs != 0 || r.EndMs != 0 || r.MaxFrames != 0 {
			return newError(
				CodeInvalidPullRequest,
				"kind",
				"latest request must not set count, sinceFrameId, max, windowMs, endMs or maxFrames",
				map[string]any{
					"kind": string(r.Kind), "count": r.Count, "sinceFrameId": r.SinceFrameID,
					"max": r.Max, "windowMs": r.WindowMs, "endMs": r.EndMs, "maxFrames": r.MaxFrames,
				},
			)
		}
	case PullKindLastN:
		if r.Count < 1 {
			return newError(
				CodeInvalidPullRequest,
				"count",
				fmt.Sprintf("lastN request requires count >= 1, got %d", r.Count),
				map[string]any{"kind": string(r.Kind), "count": r.Count},
			)
		}
		if r.SinceFrameID != 0 || r.Max != 0 || r.WindowMs != 0 || r.EndMs != 0 || r.MaxFrames != 0 {
			return newError(
				CodeInvalidPullRequest,
				"kind",
				"lastN request must not set sinceFrameId, max, windowMs, endMs or maxFrames",
				map[string]any{
					"kind": string(r.Kind), "sinceFrameId": r.SinceFrameID, "max": r.Max,
					"windowMs": r.WindowMs, "endMs": r.EndMs, "maxFrames": r.MaxFrames,
				},
			)
		}
	case PullKindSince:
		if r.Max < 1 {
			return newError(
				CodeInvalidPullRequest,
				"max",
				fmt.Sprintf("since request requires max >= 1, got %d", r.Max),
				map[string]any{"kind": string(r.Kind), "max": r.Max},
			)
		}
		if r.Count != 0 {
			return newError(
				CodeInvalidPullRequest,
				"count",
				"since request must not set count",
				map[string]any{"kind": string(r.Kind), "count": r.Count},
			)
		}
		if r.WindowMs != 0 || r.EndMs != 0 || r.MaxFrames != 0 {
			return newError(
				CodeInvalidPullRequest,
				"kind",
				"since request must not set windowMs, endMs or maxFrames",
				map[string]any{
					"kind": string(r.Kind), "windowMs": r.WindowMs,
					"endMs": r.EndMs, "maxFrames": r.MaxFrames,
				},
			)
		}
	case PullKindWindow:
		if r.Count != 0 || r.SinceFrameID != 0 || r.Max != 0 {
			return newError(
				CodeInvalidPullRequest,
				"kind",
				"window request must not set count, sinceFrameId or max",
				map[string]any{
					"kind": string(r.Kind), "count": r.Count,
					"sinceFrameId": r.SinceFrameID, "max": r.Max,
				},
			)
		}
		if r.WindowMs < MinHistoryWindowMs || r.WindowMs > MaxHistoryWindowMs {
			return newError(
				CodeInvalidPullRequest,
				"windowMs",
				fmt.Sprintf("window request requires windowMs in %d..%d, got %d", MinHistoryWindowMs, MaxHistoryWindowMs, r.WindowMs),
				map[string]any{
					"kind": string(r.Kind), "windowMs": r.WindowMs,
					"min": MinHistoryWindowMs, "max": MaxHistoryWindowMs,
				},
			)
		}
		if r.EndMs < 0 || r.EndMs >= r.WindowMs {
			return newError(
				CodeInvalidPullRequest,
				"endMs",
				fmt.Sprintf("window request requires 0 <= endMs < windowMs (%d), got %d", r.WindowMs, r.EndMs),
				map[string]any{"kind": string(r.Kind), "windowMs": r.WindowMs, "endMs": r.EndMs},
			)
		}
		if r.MaxFrames < 1 || r.MaxFrames > MaxWindowFrames {
			return newError(
				CodeInvalidPullRequest,
				"maxFrames",
				fmt.Sprintf("window request requires maxFrames in 1..%d, got %d", MaxWindowFrames, r.MaxFrames),
				map[string]any{"kind": string(r.Kind), "maxFrames": r.MaxFrames, "max": MaxWindowFrames},
			)
		}
	default:
		return newError(
			CodeInvalidPullRequest,
			"kind",
			fmt.Sprintf("unsupported pull kind %q", r.Kind),
			map[string]any{"kind": string(r.Kind)},
		)
	}
	if r.MaxBytes < 0 {
		return newError(
			CodeInvalidPullRequest,
			"maxBytes",
			fmt.Sprintf("maxBytes must be >= 0, got %d", r.MaxBytes),
			map[string]any{"maxBytes": r.MaxBytes},
		)
	}
	return nil
}

// PullResult is the response to an explicit PullRequest. Frames include full
// metadata as JSON; their Data bytes are carried in-memory and excluded from
// JSON so callers must use a dedicated resource/blob transport for bytes.
type PullResult struct {
	Kind       PullKind       `json:"kind"`
	Frames     []EncodedImage `json:"frames"`
	FrameCount int            `json:"frameCount"`
	ByteCount  int            `json:"byteCount"`
	Truncated  bool           `json:"truncated"`
	Buffer     BufferStats    `json:"buffer"`
	// Additive window-query fields (populated only for PullKindWindow).
	RequestedWindowMs  int      `json:"requestedWindowMs,omitempty"`
	EndMs              int      `json:"endMs,omitempty"`
	AvailableWindowMs  int64    `json:"availableWindowMs,omitempty"`
	OldestCapturedAtUs int64    `json:"oldestCapturedAtUs,omitempty"`
	NewestCapturedAtUs int64    `json:"newestCapturedAtUs,omitempty"`
	Degraded           bool     `json:"degraded,omitempty"`
	DegradedReasons    []string `json:"degradedReasons,omitempty"`
}

// TurnState describes whether a model turn is currently active.
type TurnState string

const (
	// TurnStateIdle means no turn is active.
	TurnStateIdle TurnState = "idle"
	// TurnStateBusy means a model turn is active (thinking/acting/waiting).
	TurnStateBusy TurnState = "busy"
)

// TurnAction describes the outcome of a turn/user-input transition.
type TurnAction string

const (
	// TurnActionStartTurn means a new turn started.
	TurnActionStartTurn TurnAction = "startTurn"
	// TurnActionInterruptAndStart means the busy turn was cancelled and a new
	// turn started immediately.
	TurnActionInterruptAndStart TurnAction = "interruptAndStart"
	// TurnActionQueued means new user input was queued until the next safe
	// boundary.
	TurnActionQueued TurnAction = "queued"
	// TurnActionStartQueuedTurn means a queued input started a new turn at a
	// safe boundary.
	TurnActionStartQueuedTurn TurnAction = "startQueuedTurn"
	// TurnActionEndTurn means the active turn ended with no queued input.
	TurnActionEndTurn TurnAction = "endTurn"
)

// TurnControllerOptions configures a TurnController.
type TurnControllerOptions struct {
	// DefaultPolicy is used when HandleUserInput is called with an empty
	// policy. Empty defaults to TurnPolicyInterrupt.
	DefaultPolicy TurnPolicy `json:"defaultPolicy,omitempty"`
}

// TurnDecision is the result of BeginTurn, EndTurn or HandleUserInput.
type TurnDecision struct {
	Action                TurnAction `json:"action"`
	TurnID                uint64     `json:"turnId"`
	PreviousTurnID        uint64     `json:"previousTurnId,omitempty"`
	Policy                TurnPolicy `json:"policy"`
	Interrupted           bool       `json:"interrupted"`
	CancelActiveTurn      bool       `json:"cancelActiveTurn"`
	DropQueued            bool       `json:"dropQueued"`
	InvalidatedChallenges bool       `json:"invalidatedChallenges"`
	BufferCleared         bool       `json:"bufferCleared"`
	ClearedFrames         int        `json:"clearedFrames"`
	QueuedInputs          int        `json:"queuedInputs"`
	AutoReplayActions     bool       `json:"autoReplayActions"`
}

// TurnStats is a JSON-friendly snapshot of turn controller state/counters.
type TurnStats struct {
	State           TurnState  `json:"state"`
	TurnID          uint64     `json:"turnId"`
	DefaultPolicy   TurnPolicy `json:"defaultPolicy"`
	QueuedInputs    int        `json:"queuedInputs"`
	Interrupts      uint64     `json:"interrupts"`
	Queued          uint64     `json:"queued"`
	TurnsStarted    uint64     `json:"turnsStarted"`
	TurnsEnded      uint64     `json:"turnsEnded"`
	Pulls           uint64     `json:"pulls"`
	DeliveredFrames uint64     `json:"deliveredFrames"`
	DeliveredBytes  int        `json:"deliveredBytes"`
}

// TurnController combines the visual frame buffer with turn-gated pull
// delivery and user-input preemption semantics.
//
// Model-busy behavior: pushing frames while busy only writes to the buffer.
// The controller exposes no API that pushes/emits frames proactively; frames
// leave only as the return value of an explicit, validated Pull call.
// TurnController is safe for concurrent use.
type TurnController struct {
	mu              sync.Mutex
	buf             *ImageBuffer
	defaultPolicy   TurnPolicy
	state           TurnState
	turnID          uint64
	queuedInputs    int
	interrupts      uint64
	queued          uint64
	turnsStarted    uint64
	turnsEnded      uint64
	pulls           uint64
	deliveredFrames uint64
	deliveredBytes  int
}

// NewTurnController creates a controller bound to buf. buf must be non-nil.
func NewTurnController(buf *ImageBuffer, opts TurnControllerOptions) (*TurnController, error) {
	if buf == nil {
		return nil, newError(CodeInvalidArgument, "buffer", "image buffer is required", nil)
	}
	policy := opts.DefaultPolicy
	if policy == "" {
		policy = TurnPolicyInterrupt
	}
	if !policy.Valid() {
		return nil, newError(
			CodeInvalidTurnPolicy,
			"defaultPolicy",
			fmt.Sprintf("unsupported default turn policy %q", policy),
			map[string]any{"policy": string(policy)},
		)
	}
	return &TurnController{
		buf:           buf,
		defaultPolicy: policy,
		state:         TurnStateIdle,
	}, nil
}

// Buffer returns the attached visual frame buffer.
func (c *TurnController) Buffer() *ImageBuffer {
	return c.buf
}

// PushFrame adds a captured frame to the buffer. It never delivers frames to
// the model.
func (c *TurnController) PushFrame(frame EncodedImage) error {
	return c.buf.Push(frame)
}

// BeginTurn marks the start of a model turn and clears the frame buffer at
// the turn boundary so images from an older turn never leak into the new one.
// Calling it while a turn is busy is treated as an interrupt: queued inputs
// are dropped, pending confirmations/challenges are invalidated, and a fresh
// turn starts immediately.
func (c *TurnController) BeginTurn() TurnDecision {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev := c.turnID
	if c.state == TurnStateBusy {
		c.interrupts++
		dropped := c.queuedInputs > 0
		c.queuedInputs = 0
		c.turnsEnded++
		cleared, removed := c.clearAtBoundaryLocked()
		c.turnID++
		c.turnsStarted++
		c.state = TurnStateBusy
		return TurnDecision{
			Action:                TurnActionInterruptAndStart,
			TurnID:                c.turnID,
			PreviousTurnID:        prev,
			Policy:                c.defaultPolicy,
			Interrupted:           true,
			CancelActiveTurn:      true,
			DropQueued:            dropped,
			InvalidatedChallenges: true,
			BufferCleared:         cleared,
			ClearedFrames:         removed,
			QueuedInputs:          c.queuedInputs,
			AutoReplayActions:     false,
		}
	}
	cleared, removed := c.clearAtBoundaryLocked()
	c.turnID++
	c.turnsStarted++
	c.state = TurnStateBusy
	return TurnDecision{
		Action:         TurnActionStartTurn,
		TurnID:         c.turnID,
		PreviousTurnID: prev,
		Policy:         c.defaultPolicy,
		BufferCleared:  cleared,
		ClearedFrames:  removed,
		QueuedInputs:   c.queuedInputs,
	}
}

// EndTurn ends the active turn at a safe boundary. If user input was queued,
// it starts a new turn for the next queued input (clearing old images at the
// boundary); otherwise the controller returns to idle.
func (c *TurnController) EndTurn() TurnDecision {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != TurnStateBusy {
		return TurnDecision{
			Action:       TurnActionEndTurn,
			TurnID:       c.turnID,
			Policy:       c.defaultPolicy,
			QueuedInputs: c.queuedInputs,
		}
	}
	c.turnsEnded++
	prev := c.turnID
	if c.queuedInputs > 0 {
		c.queuedInputs--
		cleared, removed := c.clearAtBoundaryLocked()
		c.turnID++
		c.turnsStarted++
		c.state = TurnStateBusy
		return TurnDecision{
			Action:         TurnActionStartQueuedTurn,
			TurnID:         c.turnID,
			PreviousTurnID: prev,
			Policy:         c.defaultPolicy,
			BufferCleared:  cleared,
			ClearedFrames:  removed,
			QueuedInputs:   c.queuedInputs,
		}
	}
	c.state = TurnStateIdle
	cleared, removed := c.clearAtBoundaryLocked()
	return TurnDecision{
		Action:        TurnActionEndTurn,
		TurnID:        c.turnID,
		Policy:        c.defaultPolicy,
		BufferCleared: cleared,
		ClearedFrames: removed,
		QueuedInputs:  c.queuedInputs,
	}
}

// HandleUserInput applies the configured preemption policy to new user input.
// An empty policy uses the controller's DefaultPolicy.
func (c *TurnController) HandleUserInput(policy TurnPolicy) (TurnDecision, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	effective := policy
	if effective == "" {
		effective = c.defaultPolicy
	}
	if !effective.Valid() {
		return TurnDecision{}, newError(
			CodeInvalidTurnPolicy,
			"policy",
			fmt.Sprintf("unsupported turn policy %q", effective),
			map[string]any{"policy": string(effective)},
		)
	}
	if c.state != TurnStateBusy {
		prev := c.turnID
		cleared, removed := c.clearAtBoundaryLocked()
		c.turnID++
		c.turnsStarted++
		c.state = TurnStateBusy
		return TurnDecision{
			Action:         TurnActionStartTurn,
			TurnID:         c.turnID,
			PreviousTurnID: prev,
			Policy:         effective,
			BufferCleared:  cleared,
			ClearedFrames:  removed,
			QueuedInputs:   c.queuedInputs,
		}, nil
	}
	switch effective {
	case TurnPolicyInterrupt:
		prev := c.turnID
		c.interrupts++
		dropped := c.queuedInputs > 0
		c.queuedInputs = 0
		cleared, removed := c.clearAtBoundaryLocked()
		c.turnsEnded++
		c.turnID++
		c.turnsStarted++
		c.state = TurnStateBusy
		return TurnDecision{
			Action:                TurnActionInterruptAndStart,
			TurnID:                c.turnID,
			PreviousTurnID:        prev,
			Policy:                effective,
			Interrupted:           true,
			CancelActiveTurn:      true,
			DropQueued:            dropped,
			InvalidatedChallenges: true,
			BufferCleared:         cleared,
			ClearedFrames:         removed,
			QueuedInputs:          c.queuedInputs,
			AutoReplayActions:     false,
		}, nil
	case TurnPolicyQueue:
		c.queued++
		c.queuedInputs++
		return TurnDecision{
			Action:       TurnActionQueued,
			TurnID:       c.turnID,
			Policy:       effective,
			QueuedInputs: c.queuedInputs,
		}, nil
	}
	return TurnDecision{}, newError(
		CodeInvalidTurnPolicy,
		"policy",
		fmt.Sprintf("unsupported turn policy %q", effective),
		map[string]any{"policy": string(effective)},
	)
}

// Pull returns buffered frames in response to an explicit request. It is the
// only delivery path; invalid requests return a structured error and do not
// change delivery counters.
func (c *TurnController) Pull(req PullRequest) (PullResult, error) {
	if err := req.Validate(); err != nil {
		return PullResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	var frames []EncodedImage
	var windowRes WindowResult
	isWindow := req.Kind == PullKindWindow
	truncated := false
	degraded := false
	var reasons []string
	switch req.Kind {
	case PullKindLatest:
		frames = []EncodedImage{}
		if f, ok := c.buf.Latest(); ok {
			frames = append(frames, f)
		}
	case PullKindLastN:
		frames = c.buf.LastN(req.Count)
	case PullKindSince:
		frames = c.buf.Since(req.SinceFrameID, req.Max)
	case PullKindWindow:
		windowRes = c.buf.Window(req.WindowMs, req.EndMs, req.MaxFrames)
		frames = windowRes.Frames
		truncated = windowRes.Truncated
		degraded = windowRes.Degraded
		reasons = append(reasons, windowRes.Reasons...)
	}
	if frames == nil {
		frames = []EncodedImage{}
	}

	if req.MaxBytes > 0 && len(frames) > 0 {
		selectedRev := make([]EncodedImage, 0, len(frames))
		total := 0
		for i := len(frames) - 1; i >= 0; i-- {
			size := len(frames[i].Data)
			if total+size > req.MaxBytes {
				truncated = true
				if isWindow {
					reasons = appendReasonUnique(reasons, "frames_omitted_for_max_bytes")
					degraded = true
				}
				break
			}
			selectedRev = append(selectedRev, frames[i])
			total += size
		}
		frames = make([]EncodedImage, len(selectedRev))
		for i := range selectedRev {
			frames[i] = selectedRev[len(selectedRev)-1-i]
		}
	}

	byteCount := 0
	for i := range frames {
		byteCount += len(frames[i].Data)
	}
	c.pulls++
	c.deliveredFrames += uint64(len(frames))
	c.deliveredBytes += byteCount
	result := PullResult{
		Kind:       req.Kind,
		Frames:     frames,
		FrameCount: len(frames),
		ByteCount:  byteCount,
		Truncated:  truncated,
		Buffer:     c.buf.Stats(),
	}
	if isWindow {
		result.RequestedWindowMs = windowRes.RequestedWindowMs
		result.EndMs = windowRes.EndMs
		result.AvailableWindowMs = windowRes.AvailableWindowMs
		if len(frames) > 0 {
			result.OldestCapturedAtUs = frames[0].CapturedAtUs
			result.NewestCapturedAtUs = frames[len(frames)-1].CapturedAtUs
		}
		result.Degraded = degraded
		result.DegradedReasons = reasons
	}
	return result, nil
}

// State returns the current turn state.
func (c *TurnController) State() TurnState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Stats returns a snapshot of turn state and counters.
func (c *TurnController) Stats() TurnStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return TurnStats{
		State:           c.state,
		TurnID:          c.turnID,
		DefaultPolicy:   c.defaultPolicy,
		QueuedInputs:    c.queuedInputs,
		Interrupts:      c.interrupts,
		Queued:          c.queued,
		TurnsStarted:    c.turnsStarted,
		TurnsEnded:      c.turnsEnded,
		Pulls:           c.pulls,
		DeliveredFrames: c.deliveredFrames,
		DeliveredBytes:  c.deliveredBytes,
	}
}

// clearAtBoundaryLocked always clears buffered images at a turn boundary;
// there is no option to retain cross-turn images.
func (c *TurnController) clearAtBoundaryLocked() (cleared bool, removed int) {
	return true, c.buf.clearWithCount()
}
