package input

import (
	"errors"
	"fmt"
)

// LeaseKind identifies what physical input a HeldLease owns.
type LeaseKind string

const (
	// LeaseKindKey is a non-modifier keyboard key.
	LeaseKindKey LeaseKind = "key"
	// LeaseKindMouseButton is a mouse button.
	LeaseKindMouseButton LeaseKind = "mouse_button"
	// LeaseKindModifier is a modifier key (Ctrl/Alt/Shift/Win). Modifiers are
	// always released after non-modifier leases.
	LeaseKindModifier LeaseKind = "modifier"
	// LeaseKindDrag is a drag gesture lease covering press-to-release.
	LeaseKindDrag LeaseKind = "drag"
)

// Valid reports whether k is a documented lease kind.
func (k LeaseKind) Valid() bool {
	switch k {
	case LeaseKindKey, LeaseKindMouseButton, LeaseKindModifier, LeaseKindDrag:
		return true
	default:
		return false
	}
}

// LeaseState is the lifecycle state of a HeldLease.
type LeaseState string

const (
	// LeaseStateHeld means the input is registered and held.
	LeaseStateHeld LeaseState = "held"
	// LeaseStateReleasing means a release is in progress (for example after an
	// expiry or an explicit release command).
	LeaseStateReleasing LeaseState = "releasing"
	// LeaseStateReleased means the release was confirmed; the lease is terminal.
	LeaseStateReleased LeaseState = "released"
	// LeaseStateFailed means a release attempt failed; the input may still be
	// physically held and the lease remains active for a retry.
	LeaseStateFailed LeaseState = "failed"
)

// Hold TTL policy from 04-input-takeover.md §2.5: default 10s, hard cap 30s.
const (
	DefaultHoldTTLMs = 10000
	MaxHoldTTLMs     = 30000
	usPerMs          = 1000
)

// Sentinel errors returned by registry and controller policy methods.
var (
	// ErrLeaseInvalid indicates a malformed lease descriptor.
	ErrLeaseInvalid = errors.New("input: invalid held lease")
	// ErrLeaseConflict indicates a lease ID was reused for a different
	// descriptor or was already finalized.
	ErrLeaseConflict = errors.New("input: held lease conflict")
	// ErrInputAlreadyHeld indicates another active lease owns the same
	// kind/code pair.
	ErrInputAlreadyHeld = errors.New("input: input is already held")
	// ErrLeaseUnknown indicates no lease with the requested ID was registered.
	ErrLeaseUnknown = errors.New("input: unknown held lease")
	// ErrLeaseState indicates an invalid lease state transition.
	ErrLeaseState = errors.New("input: invalid held lease state")
	// ErrUnknownReleaseState is returned by a ReleaseAllWith attempt callback
	// when the physical release state is unknown. The lease is reported in
	// ReleaseAllResult.Unknown and marked failed so a later call can retry.
	ErrUnknownReleaseState = errors.New("input: release state unknown")
)

// HeldLease is the logical record of one held input. The JSON tags mirror the
// field names used in 04-input-takeover.md §2.5.
type HeldLease struct {
	LeaseID       string     `json:"leaseId"`
	ActionID      string     `json:"actionId"`
	Kind          LeaseKind  `json:"kind"`
	Code          int        `json:"code"`
	Target        string     `json:"target,omitempty"`
	AcquiredAtUs  int64      `json:"acquiredAtUs"`
	TTLMs         int        `json:"ttlMs"`
	State         LeaseState `json:"state"`
	FailureReason string     `json:"failureReason,omitempty"`

	// seq is the registry-assigned acquisition order used for release ordering.
	seq uint64
}

// ExpiresAtUs returns the inclusive expiry instant in microseconds.
func (l HeldLease) ExpiresAtUs() int64 {
	ttl := l.TTLMs
	if ttl <= 0 {
		ttl = DefaultHoldTTLMs
	}
	if ttl > MaxHoldTTLMs {
		ttl = MaxHoldTTLMs
	}
	return l.AcquiredAtUs + int64(ttl)*usPerMs
}

// normalizeLease validates the caller-supplied descriptor and applies TTL
// defaults/caps. State is forced to held.
func normalizeLease(in HeldLease) (HeldLease, error) {
	if in.LeaseID == "" {
		return HeldLease{}, fmt.Errorf("%w: leaseId is required", ErrLeaseInvalid)
	}
	if in.ActionID == "" {
		return HeldLease{}, fmt.Errorf("%w: actionId is required for lease %q", ErrLeaseInvalid, in.LeaseID)
	}
	if !in.Kind.Valid() {
		return HeldLease{}, fmt.Errorf("%w: lease %q has invalid kind %q", ErrLeaseInvalid, in.LeaseID, in.Kind)
	}
	if in.Code < 0 {
		return HeldLease{}, fmt.Errorf("%w: lease %q has negative code %d", ErrLeaseInvalid, in.LeaseID, in.Code)
	}
	if in.AcquiredAtUs < 0 {
		return HeldLease{}, fmt.Errorf("%w: lease %q has negative acquiredAtUs %d", ErrLeaseInvalid, in.LeaseID, in.AcquiredAtUs)
	}
	if in.State != "" && in.State != LeaseStateHeld {
		return HeldLease{}, fmt.Errorf("%w: lease %q cannot be registered in state %q", ErrLeaseInvalid, in.LeaseID, in.State)
	}
	out := in
	out.State = LeaseStateHeld
	out.FailureReason = ""
	if out.TTLMs <= 0 {
		out.TTLMs = DefaultHoldTTLMs
	} else if out.TTLMs > MaxHoldTTLMs {
		out.TTLMs = MaxHoldTTLMs
	}
	out.seq = 0
	return out, nil
}

func sameLeaseDescriptor(a, b HeldLease) bool {
	return a.ActionID == b.ActionID &&
		a.Kind == b.Kind &&
		a.Code == b.Code &&
		a.Target == b.Target
}
