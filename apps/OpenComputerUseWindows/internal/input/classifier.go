package input

import (
	"math"
	"sync"
)

// Classifier defaults from 04-input-takeover.md §2.2 / §2.4.
const (
	// DefaultMovementThresholdPx is the cumulative physical mouse movement
	// (Euclidean pixels) required within one window to trigger takeover.
	DefaultMovementThresholdPx = 4
	// DefaultMovementWindowMs is the movement accumulation window.
	DefaultMovementWindowMs = 150
	// DefaultDoubleEscWindowMs is the maximum interval between two Esc downs
	// that triggers the unified stop entry.
	DefaultDoubleEscWindowMs = 1000
	// KeyCodeEscape is the virtual-key code for Esc.
	KeyCodeEscape = 0x1B
	// maxFutureSkewUs bounds how far ahead of nowUs an event timestamp may be
	// before it is treated as abnormal and handled fail-safe.
	maxFutureSkewUs = 1_000_000
)

// ActivityKind identifies the physical input activity reported by the helper.
type ActivityKind string

const (
	ActivityMouseMove       ActivityKind = "mouse_move"
	ActivityMouseButtonDown ActivityKind = "mouse_button_down"
	ActivityMouseButtonUp   ActivityKind = "mouse_button_up"
	ActivityMouseWheel      ActivityKind = "mouse_wheel"
	ActivityKeyDown         ActivityKind = "key_down"
	ActivityKeyUp           ActivityKind = "key_up"
	ActivityTouch           ActivityKind = "touch"
	ActivityPen             ActivityKind = "pen"
)

// Activity source labels used to distinguish trusted local injection from
// physical/unknown and external injected activity.
const (
	// ActivitySourcePhysical is a physical device event.
	ActivitySourcePhysical = "physical"
	// ActivitySourceRaw is an event observed via Raw Input.
	ActivitySourceRaw = "raw"
	// ActivitySourceHook is an event observed via a low-level hook.
	ActivitySourceHook = "hook"
	// ActivitySourceLocalInjector marks an event emitted by our own Injector
	// (magic matched and the pending-injection flag was set).
	ActivitySourceLocalInjector = "local_injector"
	// ActivitySourceExternalInjected marks an event flagged as injected by
	// Windows without matching our local magic.
	ActivitySourceExternalInjected = "external_injected"
	// ActivitySourceUnknown marks a source that could not be determined. It is
	// handled fail-safe as physical input.
	ActivitySourceUnknown = "unknown"
)

// InputActivity is the unified activity record from 04-input-takeover.md §2.2.
// DX/DY are physical pixel deltas for mouse_move. TimestampUs is a monotonic
// microsecond timestamp; Code is a VK/scancode/button as appropriate.
type InputActivity struct {
	Kind        ActivityKind `json:"kind"`
	Code        int          `json:"code,omitempty"`
	DX          int          `json:"dx,omitempty"`
	DY          int          `json:"dy,omitempty"`
	TimestampUs int64        `json:"timestampUs"`
	Injected    bool         `json:"injected,omitempty"`
	LocalMagic  bool         `json:"localMagic,omitempty"`
	Source      string       `json:"source,omitempty"`
}

// IsLocalInjection reports whether the activity is our own trusted injection:
// either the per-process magic + pending flag matched (LocalMagic) or the
// helper explicitly labeled its source as our injector.
func (a InputActivity) IsLocalInjection() bool {
	return a.LocalMagic || a.Source == ActivitySourceLocalInjector
}

// IsExternalInjection reports whether Windows flagged the event as injected
// without matching our local magic.
func (a InputActivity) IsExternalInjection() bool {
	return !a.IsLocalInjection() && (a.Injected || a.Source == ActivitySourceExternalInjected)
}

// ClassifierConfig configures the thresholds. Zero values select documented
// defaults; boolean fields use inverted names so the zero value is the safe
// default (double-Esc enabled).
type ClassifierConfig struct {
	MovementThresholdPx int  `json:"movementThresholdPx,omitempty"`
	MovementWindowMs    int  `json:"movementWindowMs,omitempty"`
	DoubleEscWindowMs   int  `json:"doubleEscWindowMs,omitempty"`
	DoubleEscDisabled   bool `json:"doubleEscDisabled,omitempty"`
}

type resolvedClassifierConfig struct {
	movementThresholdPx int
	movementWindowMs    int
	doubleEscWindowMs   int
	doubleEscDisabled   bool
}

func resolveClassifierConfig(cfg ClassifierConfig) resolvedClassifierConfig {
	out := resolvedClassifierConfig{
		movementThresholdPx: cfg.MovementThresholdPx,
		movementWindowMs:    cfg.MovementWindowMs,
		doubleEscWindowMs:   cfg.DoubleEscWindowMs,
		doubleEscDisabled:   cfg.DoubleEscDisabled,
	}
	if out.movementThresholdPx <= 0 {
		out.movementThresholdPx = DefaultMovementThresholdPx
	}
	if out.movementWindowMs <= 0 {
		out.movementWindowMs = DefaultMovementWindowMs
	}
	if out.doubleEscWindowMs <= 0 {
		out.doubleEscWindowMs = DefaultDoubleEscWindowMs
	}
	return out
}

// TriggerKind identifies why a classification fired.
type TriggerKind string

const (
	TriggerNone          TriggerKind = ""
	TriggerMovement      TriggerKind = "movement"
	TriggerKeyDown       TriggerKind = "key_down"
	TriggerMouseButton   TriggerKind = "mouse_button"
	TriggerWheel         TriggerKind = "wheel"
	TriggerTouch         TriggerKind = "touch"
	TriggerPen           TriggerKind = "pen"
	TriggerDoubleEscStop TriggerKind = "double_esc_stop"
	TriggerFailsafe      TriggerKind = "failsafe"
)

// Classification is the pure result of classifying one InputActivity.
type Classification struct {
	// Takeover requests regular user takeover. Stop requests the unified stop
	// entry (double-Esc) and should be routed to Controller.OnStop.
	Takeover bool        `json:"takeover"`
	Stop     bool        `json:"stop"`
	Ignored  bool        `json:"ignored,omitempty"`
	Trigger  TriggerKind `json:"trigger,omitempty"`
	Reason   string      `json:"reason,omitempty"`
	// ExternalInjected is true when a non-magic injected event was
	// conservatively treated as real user activity (04 §2.2).
	ExternalInjected bool `json:"externalInjected,omitempty"`
}

// Classifier is a pure, stateful InputClassifier. It never talks to the OS.
// It is safe for concurrent use.
type Classifier struct {
	mu  sync.Mutex
	cfg resolvedClassifierConfig

	moveAccum         float64
	moveWindowStartUs int64
	moveWindowActive  bool

	lastEscUs  int64
	escPending bool

	lastEventUs   int64
	haveLastEvent bool
}

// NewClassifier creates a classifier with cfg defaults applied.
func NewClassifier(cfg ClassifierConfig) *Classifier {
	return &Classifier{cfg: resolveClassifierConfig(cfg)}
}

// Reset clears movement accumulation, pending double-Esc state and timestamp
// tracking. Controllers call this after attach/pause/resume transitions.
func (c *Classifier) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetLocked()
}

func (c *Classifier) resetLocked() {
	c.moveAccum = 0
	c.moveWindowStartUs = 0
	c.moveWindowActive = false
	c.lastEscUs = 0
	c.escPending = false
	c.lastEventUs = 0
	c.haveLastEvent = false
}

// Classify classifies one activity event at controller time nowUs.
//
// Rules (04 §2.2):
//   - Our own trusted injection (LocalMagic / local_injector source) is
//     ignored and does not affect classifier state.
//   - Other injected events (Injected without local magic) are conservatively
//     treated as real user activity: external automation or remote input may
//     be taking control.
//   - Missing/unknown source or malformed activity is treated fail-safe as
//     physical input; abnormal timestamps trigger an immediate fail-safe
//     takeover.
//   - Any real key down, mouse button down/up, wheel, touch or pen contact
//     triggers takeover immediately. A single Esc down is also a real key down;
//     two Esc downs within DoubleEscWindowMs with no other key down between
//     them additionally emit Stop (double-Esc).
//   - Mouse movement accumulates Euclidean pixels in a window starting at the
//     first movement event; reaching MovementThresholdPx within
//     MovementWindowMs (inclusive) triggers takeover.
func (c *Classifier) Classify(activity InputActivity, nowUs int64) Classification {
	c.mu.Lock()
	defer c.mu.Unlock()

	if activity.IsLocalInjection() {
		return Classification{Ignored: true, Reason: "local_injected"}
	}
	externalInjected := activity.IsExternalInjection()

	if activity.TimestampUs < 0 ||
		(c.haveLastEvent && activity.TimestampUs < c.lastEventUs) ||
		(nowUs > 0 && activity.TimestampUs-nowUs > maxFutureSkewUs) {
		c.resetLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerFailsafe,
			Reason:           "timestamp_anomaly_failsafe",
			ExternalInjected: externalInjected,
		}
	}
	c.haveLastEvent = true
	c.lastEventUs = activity.TimestampUs

	switch activity.Kind {
	case ActivityKeyDown:
		return c.classifyKeyDownLocked(activity, externalInjected)
	case ActivityKeyUp:
		return Classification{Reason: "key_up", ExternalInjected: externalInjected}
	case ActivityMouseButtonDown, ActivityMouseButtonUp:
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerMouseButton,
			Reason:           string(activity.Kind),
			ExternalInjected: externalInjected,
		}
	case ActivityMouseWheel:
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerWheel,
			Reason:           "mouse_wheel",
			ExternalInjected: externalInjected,
		}
	case ActivityTouch:
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerTouch,
			Reason:           "touch",
			ExternalInjected: externalInjected,
		}
	case ActivityPen:
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerPen,
			Reason:           "pen",
			ExternalInjected: externalInjected,
		}
	case ActivityMouseMove:
		return c.classifyMoveLocked(activity, externalInjected)
	default:
		c.resetLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerFailsafe,
			Reason:           "unknown_activity_failsafe",
			ExternalInjected: externalInjected,
		}
	}
}

func (c *Classifier) classifyKeyDownLocked(activity InputActivity, externalInjected bool) Classification {
	if activity.Code == KeyCodeEscape {
		if !c.cfg.doubleEscDisabled {
			windowUs := int64(c.cfg.doubleEscWindowMs) * usPerMs
			deltaUs := activity.TimestampUs - c.lastEscUs
			if c.escPending && deltaUs >= 0 && deltaUs <= windowUs {
				c.escPending = false
				c.lastEscUs = 0
				c.clearMovementLocked()
				return Classification{
					Stop:             true,
					Trigger:          TriggerDoubleEscStop,
					Reason:           "double_esc",
					ExternalInjected: externalInjected,
				}
			}
			// This Esc becomes the first press of a new sequence.
			c.escPending = true
			c.lastEscUs = activity.TimestampUs
		}
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerKeyDown,
			Reason:           "key_down",
			ExternalInjected: externalInjected,
		}
	}

	// Any other key down breaks a pending double-Esc sequence.
	c.escPending = false
	c.lastEscUs = 0
	c.clearMovementLocked()
	return Classification{
		Takeover:         true,
		Trigger:          TriggerKeyDown,
		Reason:           "key_down",
		ExternalInjected: externalInjected,
	}
}

func (c *Classifier) classifyMoveLocked(activity InputActivity, externalInjected bool) Classification {
	dist := math.Hypot(float64(activity.DX), float64(activity.DY))
	if dist <= 0 {
		return Classification{Reason: "move_zero", ExternalInjected: externalInjected}
	}

	windowUs := int64(c.cfg.movementWindowMs) * usPerMs
	if !c.moveWindowActive || activity.TimestampUs-c.moveWindowStartUs > windowUs {
		c.moveWindowActive = true
		c.moveWindowStartUs = activity.TimestampUs
		c.moveAccum = 0
	}
	c.moveAccum += dist
	if c.moveAccum >= float64(c.cfg.movementThresholdPx) {
		c.clearMovementLocked()
		return Classification{
			Takeover:         true,
			Trigger:          TriggerMovement,
			Reason:           "movement_threshold",
			ExternalInjected: externalInjected,
		}
	}
	return Classification{
		Reason:           "below_threshold",
		ExternalInjected: externalInjected,
	}
}

func (c *Classifier) clearMovementLocked() {
	c.moveAccum = 0
	c.moveWindowStartUs = 0
	c.moveWindowActive = false
}
