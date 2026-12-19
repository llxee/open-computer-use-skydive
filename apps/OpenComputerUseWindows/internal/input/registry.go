package input

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

type inputKey struct {
	kind LeaseKind
	code int
}

// LeaseExpiredEvent is delivered to listeners when a lease TTL expires.
// It corresponds to the helper -> Core input/lease_expired notification.
type LeaseExpiredEvent struct {
	Lease HeldLease `json:"lease"`
	NowUs int64     `json:"timestampUs"`
}

// ReleaseAllResult mirrors the input.releaseAll response fields in
// 04-input-takeover.md §2.5.
type ReleaseAllResult struct {
	// Released contains leases transitioned to released by this call, in the
	// order release was attempted (most recently acquired first, modifiers
	// last). A repeated ReleaseAll never re-reports already released leases.
	Released []HeldLease `json:"released"`
	// Failed contains leases whose release attempt failed. They stay active
	// (state failed) so a later ReleaseAll can retry them.
	Failed []HeldLease `json:"failed"`
	// Unknown contains leases whose physical state could not be determined
	// (attempt returned ErrUnknownReleaseState). They are marked failed with
	// reason "unknown_state" and remain active for a retry.
	Unknown []HeldLease `json:"unknown"`
}

// RegistrySummary is a point-in-time snapshot of the registry.
type RegistrySummary struct {
	Total     int `json:"total"`
	Held      int `json:"held"`
	Releasing int `json:"releasing"`
	Released  int `json:"released"`
	Failed    int `json:"failed"`
	// Active lists held, releasing and failed leases in the order they would
	// be released.
	Active []HeldLease `json:"active"`
}

type expiredListener struct {
	id uint64
	fn func(LeaseExpiredEvent)
}

// HeldInputRegistry is the Core-side logical table of held inputs. It is
// concurrency-safe. It never sends OS input; callers (or a helper mirror) are
// responsible for the physical up/down matching a lease transition.
type HeldInputRegistry struct {
	mu              sync.Mutex
	leases          map[string]*HeldLease
	activeByInput   map[inputKey]string
	inFlightRelease map[string]uint64
	nextSeq         uint64
	listeners       []expiredListener
	nextListenerID  uint64
}

// NewHeldInputRegistry creates an empty registry.
func NewHeldInputRegistry() *HeldInputRegistry {
	return &HeldInputRegistry{
		leases:          make(map[string]*HeldLease),
		activeByInput:   make(map[inputKey]string),
		inFlightRelease: make(map[string]uint64),
	}
}

// Acquire registers a held lease before any physical down is sent ("先登记、
// 后按下"). It is idempotent for the same LeaseID with the same descriptor
// while the lease is still active, and rejects conflicting reuse:
//
//   - Reusing a LeaseID with a different ActionID/Kind/Code/Target, or after
//     the lease was finalized (released/failed), returns ErrLeaseConflict.
//   - Acquiring a different LeaseID while another active lease owns the same
//     Kind+Code returns ErrInputAlreadyHeld.
//
// TTLMs <= 0 defaults to DefaultHoldTTLMs and values above MaxHoldTTLMs are
// clamped to MaxHoldTTLMs; the normalized lease is returned.
func (r *HeldInputRegistry) Acquire(lease HeldLease) (HeldLease, error) {
	normalized, err := normalizeLease(lease)
	if err != nil {
		return HeldLease{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.leases[normalized.LeaseID]; ok {
		if !sameLeaseDescriptor(*existing, normalized) {
			return HeldLease{}, fmt.Errorf("%w: lease id %q reused with a different descriptor", ErrLeaseConflict, normalized.LeaseID)
		}
		if existing.State == LeaseStateHeld || existing.State == LeaseStateReleasing {
			return *existing, nil
		}
		return *existing, fmt.Errorf("%w: lease %q is already finalized as %s", ErrLeaseConflict, normalized.LeaseID, existing.State)
	}

	key := inputKey{kind: normalized.Kind, code: normalized.Code}
	if holderID, ok := r.activeByInput[key]; ok {
		return HeldLease{}, fmt.Errorf("%w: %s code %d is held by lease %q", ErrInputAlreadyHeld, normalized.Kind, normalized.Code, holderID)
	}

	r.nextSeq++
	normalized.seq = r.nextSeq
	r.leases[normalized.LeaseID] = &normalized
	r.activeByInput[key] = normalized.LeaseID
	return normalized, nil
}

// RegisterDown is the explicit "register before down" entry point from
// 04-input-takeover.md §2.5 rule 1. It is semantically identical to Acquire.
func (r *HeldInputRegistry) RegisterDown(lease HeldLease) (HeldLease, error) {
	return r.Acquire(lease)
}

// Get returns a copy of the lease record, including finalized leases retained
// for recent action reporting.
func (r *HeldInputRegistry) Get(leaseID string) (HeldLease, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.leases[leaseID]
	if !ok {
		return HeldLease{}, false
	}
	return *rec, true
}

// Release marks a previously registered lease as released (the logical side of
// a physical up). Releasing an unknown lease ID returns ErrLeaseUnknown;
// releasing an already released lease is an idempotent no-op with changed
// false. Releasing a held, releasing or failed lease transitions it to
// released and frees its kind/code for a later Acquire.
func (r *HeldInputRegistry) Release(leaseID string) (lease HeldLease, changed bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.leases[leaseID]
	if !ok {
		return HeldLease{}, false, fmt.Errorf("%w: %q", ErrLeaseUnknown, leaseID)
	}
	switch rec.State {
	case LeaseStateReleased:
		return *rec, false, nil
	case LeaseStateHeld, LeaseStateReleasing, LeaseStateFailed:
		rec.State = LeaseStateReleased
		rec.FailureReason = ""
		delete(r.inFlightRelease, leaseID)
		delete(r.activeByInput, inputKey{kind: rec.Kind, code: rec.Code})
		return *rec, true, nil
	default:
		return *rec, false, fmt.Errorf("%w: lease %q has state %q", ErrLeaseState, leaseID, rec.State)
	}
}

// MarkReleasing transitions a held lease to releasing. Calling it on a lease
// already in releasing is an idempotent no-op. Released and failed leases
// cannot enter releasing.
func (r *HeldInputRegistry) MarkReleasing(leaseID string) (HeldLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.leases[leaseID]
	if !ok {
		return HeldLease{}, fmt.Errorf("%w: %q", ErrLeaseUnknown, leaseID)
	}
	switch rec.State {
	case LeaseStateHeld:
		rec.State = LeaseStateReleasing
		return *rec, nil
	case LeaseStateReleasing:
		return *rec, nil
	default:
		return *rec, fmt.Errorf("%w: lease %q cannot enter releasing from %s", ErrLeaseState, leaseID, rec.State)
	}
}

// FailRelease records that a release attempt for leaseID failed. The lease
// stays active in state failed (its kind/code remains reserved because the
// input may still be physically down) and is reported in later ReleaseAll
// calls as Failed until a retry succeeds.
func (r *HeldInputRegistry) FailRelease(leaseID, reason string) (HeldLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.leases[leaseID]
	if !ok {
		return HeldLease{}, fmt.Errorf("%w: %q", ErrLeaseUnknown, leaseID)
	}
	if rec.State == LeaseStateReleased {
		return *rec, fmt.Errorf("%w: lease %q is already released", ErrLeaseState, leaseID)
	}
	if reason == "" {
		reason = "release_failed"
	}
	rec.State = LeaseStateFailed
	rec.FailureReason = reason
	delete(r.inFlightRelease, leaseID)
	return *rec, nil
}

// ReleaseOrder returns active leases sorted in documented release order:
// most-recently acquired first (后按先放) among non-modifiers, with all
// modifier leases last (拖拽/选择先结束，再放 Shift/Ctrl/Alt/Win). Within the
// modifiers group the most-recently acquired modifier is also released first.
func (r *HeldInputRegistry) ReleaseOrder() []HeldLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activeReleaseOrderLocked("")
}

// ReleaseAll releases every active lease assuming physical release succeeds.
// It is equivalent to ReleaseAllWith(nil).
func (r *HeldInputRegistry) ReleaseAll() ReleaseAllResult {
	return r.ReleaseAllWith(nil)
}

// ReleaseAllWith releases every active lease (state held, releasing or failed)
// in documented release order. If attempt is non-nil it is called once per
// lease outside the registry lock; a nil error marks the lease released, an
// error wrapping ErrUnknownReleaseState reports it in Unknown, and any other
// error reports it in Failed. Already released leases are never attempted
// again, so repeated calls are idempotent. Concurrent calls do not attempt the
// same lease twice at the same time.
func (r *HeldInputRegistry) ReleaseAllWith(attempt func(HeldLease) error) ReleaseAllResult {
	result := ReleaseAllResult{
		Released: []HeldLease{},
		Failed:   []HeldLease{},
		Unknown:  []HeldLease{},
	}

	if attempt == nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, candidate := range r.activeReleaseOrderLocked("") {
			rec, ok := r.leases[candidate.LeaseID]
			if !ok || rec.seq != candidate.seq || rec.State == LeaseStateReleased {
				continue
			}
			rec.State = LeaseStateReleased
			rec.FailureReason = ""
			delete(r.inFlightRelease, rec.LeaseID)
			delete(r.activeByInput, inputKey{kind: rec.Kind, code: rec.Code})
			result.Released = append(result.Released, *rec)
		}
		return result
	}

	r.mu.Lock()
	candidates := r.activeReleaseOrderLocked("")
	taken := make([]HeldLease, 0, len(candidates))
	for _, candidate := range candidates {
		if r.inFlightRelease[candidate.LeaseID] == candidate.seq {
			continue
		}
		r.inFlightRelease[candidate.LeaseID] = candidate.seq
		taken = append(taken, candidate)
	}
	r.mu.Unlock()

	for _, lease := range taken {
		err := callReleaseAttempt(attempt, lease)

		r.mu.Lock()
		if r.inFlightRelease[lease.LeaseID] == lease.seq {
			delete(r.inFlightRelease, lease.LeaseID)
		}
		rec, ok := r.leases[lease.LeaseID]
		if !ok || rec.seq != lease.seq || rec.State == LeaseStateReleased {
			r.mu.Unlock()
			continue
		}
		switch {
		case err == nil:
			rec.State = LeaseStateReleased
			rec.FailureReason = ""
			delete(r.activeByInput, inputKey{kind: rec.Kind, code: rec.Code})
			result.Released = append(result.Released, *rec)
		case errors.Is(err, ErrUnknownReleaseState):
			rec.State = LeaseStateFailed
			rec.FailureReason = "unknown_state"
			result.Unknown = append(result.Unknown, *rec)
		default:
			rec.State = LeaseStateFailed
			rec.FailureReason = err.Error()
			result.Failed = append(result.Failed, *rec)
		}
		r.mu.Unlock()
	}
	return result
}

func callReleaseAttempt(attempt func(HeldLease) error, lease HeldLease) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("release attempt panicked: %v", rec)
		}
	}()
	return attempt(lease)
}

// Expired returns held leases whose TTL has elapsed at nowUs (inclusive),
// in documented release order. It does not mutate lease state.
func (r *HeldInputRegistry) Expired(nowUs int64) []HeldLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.expiredLocked(nowUs)
}

func (r *HeldInputRegistry) expiredLocked(nowUs int64) []HeldLease {
	expired := make([]HeldLease, 0)
	for _, rec := range r.leases {
		if rec.State == LeaseStateHeld && nowUs >= rec.ExpiresAtUs() {
			expired = append(expired, *rec)
		}
	}
	sortForRelease(expired)
	return expired
}

// ExpireDue transitions held leases whose TTL has elapsed at nowUs from held to
// releasing, emits a lease_expired event to registered listeners, and returns
// the affected leases in release order. Callers complete each release with
// Release (success) or FailRelease (failure); a second ExpireDue for the same
// lease does not emit a duplicate event.
func (r *HeldInputRegistry) ExpireDue(nowUs int64) []HeldLease {
	r.mu.Lock()
	expired := r.expiredLocked(nowUs)
	affected := make([]HeldLease, 0, len(expired))
	for _, lease := range expired {
		rec, ok := r.leases[lease.LeaseID]
		if !ok || rec.seq != lease.seq || rec.State != LeaseStateHeld {
			continue
		}
		rec.State = LeaseStateReleasing
		affected = append(affected, *rec)
	}
	listeners := make([]func(LeaseExpiredEvent), len(r.listeners))
	for i, l := range r.listeners {
		listeners[i] = l.fn
	}
	r.mu.Unlock()

	for _, lease := range affected {
		ev := LeaseExpiredEvent{Lease: lease, NowUs: nowUs}
		for _, fn := range listeners {
			fn(ev)
		}
	}
	return affected
}

// OnLeaseExpired registers a listener for lease_expired events emitted by
// ExpireDue. Listeners are invoked in registration order outside the registry
// lock. The returned function unsubscribes the listener and is safe to call
// multiple times.
func (r *HeldInputRegistry) OnLeaseExpired(fn func(LeaseExpiredEvent)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	r.mu.Lock()
	r.nextListenerID++
	id := r.nextListenerID
	r.listeners = append(r.listeners, expiredListener{id: id, fn: fn})
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			for i := range r.listeners {
				if r.listeners[i].id == id {
					r.listeners = append(r.listeners[:i], r.listeners[i+1:]...)
					break
				}
			}
		})
	}
}

// Summary returns a snapshot of registry counts and active leases.
func (r *HeldInputRegistry) Summary() RegistrySummary {
	r.mu.Lock()
	defer r.mu.Unlock()

	summary := RegistrySummary{Total: len(r.leases), Active: []HeldLease{}}
	for _, rec := range r.leases {
		switch rec.State {
		case LeaseStateHeld:
			summary.Held++
		case LeaseStateReleasing:
			summary.Releasing++
		case LeaseStateReleased:
			summary.Released++
		case LeaseStateFailed:
			summary.Failed++
		}
	}
	summary.Active = r.activeReleaseOrderLocked("")
	return summary
}

// activeReleaseOrderLocked returns active leases in release order. When state
// is non-empty it filters to that state.
func (r *HeldInputRegistry) activeReleaseOrderLocked(state LeaseState) []HeldLease {
	out := make([]HeldLease, 0)
	for _, rec := range r.leases {
		if rec.State == LeaseStateReleased {
			continue
		}
		if state != "" && rec.State != state {
			continue
		}
		out = append(out, *rec)
	}
	sortForRelease(out)
	return out
}

// sortForRelease orders non-modifiers before modifiers and, within each group,
// by descending acquisition sequence (most recently acquired first).
func sortForRelease(leases []HeldLease) {
	sort.SliceStable(leases, func(i, j int) bool {
		iMod := leases[i].Kind == LeaseKindModifier
		jMod := leases[j].Kind == LeaseKindModifier
		if iMod != jMod {
			return !iMod
		}
		return leases[i].seq > leases[j].seq
	})
}
