package input

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func leaseIDsFromLeases(leases []HeldLease) []string {
	ids := make([]string, len(leases))
	for i, lease := range leases {
		ids[i] = lease.LeaseID
	}
	return ids
}

func TestHeldInputRegistryAcquireIdempotentDefaultsAndConflicts(t *testing.T) {
	r := NewHeldInputRegistry()

	base := HeldLease{
		LeaseID:      "lease-1",
		ActionID:     "act-1",
		Kind:         LeaseKindKey,
		Code:         0x41,
		Target:       "window:1",
		AcquiredAtUs: 1_000_000,
	}
	got, err := r.Acquire(base)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if got.State != LeaseStateHeld || got.TTLMs != DefaultHoldTTLMs {
		t.Fatalf("normalized lease = %#v", got)
	}
	if got.ExpiresAtUs() != 1_000_000+DefaultHoldTTLMs*usPerMs {
		t.Fatalf("expiresAtUs = %d", got.ExpiresAtUs())
	}

	// Idempotent per lease ID with the same descriptor (timestamps/TTL are
	// normalized from the original acquisition).
	again, err := r.RegisterDown(HeldLease{
		LeaseID:      "lease-1",
		ActionID:     "act-1",
		Kind:         LeaseKindKey,
		Code:         0x41,
		Target:       "window:1",
		AcquiredAtUs: 9_999_999,
		TTLMs:        250,
	})
	if err != nil {
		t.Fatalf("idempotent RegisterDown: %v", err)
	}
	if again.AcquiredAtUs != 1_000_000 || again.TTLMs != DefaultHoldTTLMs {
		t.Fatalf("idempotent acquire changed lease: %#v", again)
	}
	if summary := r.Summary(); summary.Total != 1 || summary.Held != 1 || len(summary.Active) != 1 {
		t.Fatalf("summary after idempotent acquire = %#v", summary)
	}

	// Same lease ID with a different descriptor conflicts.
	if _, err := r.Acquire(HeldLease{LeaseID: "lease-1", ActionID: "act-2", Kind: LeaseKindKey, Code: 0x41, Target: "window:1"}); !errors.Is(err, ErrLeaseConflict) {
		t.Fatalf("same lease ID different action = %v, want ErrLeaseConflict", err)
	}
	if _, err := r.Acquire(HeldLease{LeaseID: "lease-1", ActionID: "act-1", Kind: LeaseKindKey, Code: 0x42, Target: "window:1"}); !errors.Is(err, ErrLeaseConflict) {
		t.Fatalf("same lease ID different code = %v, want ErrLeaseConflict", err)
	}

	// Different lease ID holding the same kind+code conflicts.
	if _, err := r.Acquire(HeldLease{LeaseID: "lease-dup", ActionID: "act-2", Kind: LeaseKindKey, Code: 0x41}); !errors.Is(err, ErrInputAlreadyHeld) {
		t.Fatalf("duplicate input = %v, want ErrInputAlreadyHeld", err)
	}

	// Same numeric code under a different kind is a distinct input.
	mod, err := r.Acquire(HeldLease{LeaseID: "lease-mod", ActionID: "act-1", Kind: LeaseKindModifier, Code: 0x41, TTLMs: 50_000})
	if err != nil {
		t.Fatalf("modifier acquire: %v", err)
	}
	if mod.TTLMs != MaxHoldTTLMs {
		t.Fatalf("TTL hard cap not applied: %d", mod.TTLMs)
	}

	// Negative TTL falls back to the default.
	mouse, err := r.Acquire(HeldLease{LeaseID: "lease-mouse", ActionID: "act-1", Kind: LeaseKindMouseButton, Code: 0, TTLMs: -5})
	if err != nil {
		t.Fatalf("mouse acquire: %v", err)
	}
	if mouse.TTLMs != DefaultHoldTTLMs {
		t.Fatalf("default TTL not applied: %d", mouse.TTLMs)
	}

	invalid := []HeldLease{
		{ActionID: "a", Kind: LeaseKindKey, Code: 1},
		{LeaseID: "x", Kind: LeaseKindKey, Code: 1},
		{LeaseID: "x", ActionID: "a", Kind: "bogus", Code: 1},
		{LeaseID: "x", ActionID: "a", Kind: LeaseKindKey, Code: -1},
		{LeaseID: "x", ActionID: "a", Kind: LeaseKindKey, Code: 1, AcquiredAtUs: -1},
		{LeaseID: "x", ActionID: "a", Kind: LeaseKindKey, Code: 1, State: LeaseStateReleased},
	}
	for i, lease := range invalid {
		if _, err := r.Acquire(lease); !errors.Is(err, ErrLeaseInvalid) {
			t.Fatalf("invalid lease %d: %v, want ErrLeaseInvalid", i, err)
		}
	}

	// Returned copies never alias internal records.
	got.Code = 999
	stored, ok := r.Get("lease-1")
	if !ok || stored.Code != 0x41 {
		t.Fatalf("Get returned aliased lease: %#v", stored)
	}

	// Finalized lease IDs cannot be reacquired even with the same descriptor.
	if _, _, err := r.Release("lease-1"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, err := r.Acquire(base); !errors.Is(err, ErrLeaseConflict) {
		t.Fatalf("reacquire finalized lease ID = %v, want ErrLeaseConflict", err)
	}
	// A new lease ID may acquire the freed input.
	if _, err := r.Acquire(HeldLease{LeaseID: "lease-1b", ActionID: "act-2", Kind: LeaseKindKey, Code: 0x41}); err != nil {
		t.Fatalf("acquire freed input: %v", err)
	}
}

func TestHeldInputRegistryRegisterDownPrecedesReleaseAndIdempotence(t *testing.T) {
	r := NewHeldInputRegistry()

	if _, changed, err := r.Release("missing"); !errors.Is(err, ErrLeaseUnknown) || changed {
		t.Fatalf("Release unknown = changed:%v err:%v", changed, err)
	}
	if _, err := r.MarkReleasing("missing"); !errors.Is(err, ErrLeaseUnknown) {
		t.Fatalf("MarkReleasing unknown = %v", err)
	}
	if _, err := r.FailRelease("missing", "boom"); !errors.Is(err, ErrLeaseUnknown) {
		t.Fatalf("FailRelease unknown = %v", err)
	}
	if _, ok := r.Get("missing"); ok {
		t.Fatal("Get reported unknown lease")
	}

	lease, err := r.RegisterDown(HeldLease{LeaseID: "l1", ActionID: "a1", Kind: LeaseKindMouseButton, Code: 0})
	if err != nil {
		t.Fatalf("RegisterDown: %v", err)
	}
	released, changed, err := r.Release(lease.LeaseID)
	if err != nil || !changed || released.State != LeaseStateReleased {
		t.Fatalf("Release = %#v changed=%v err=%v", released, changed, err)
	}
	again, changed, err := r.Release(lease.LeaseID)
	if err != nil || changed || again.State != LeaseStateReleased {
		t.Fatalf("idempotent Release = %#v changed=%v err=%v", again, changed, err)
	}
	if summary := r.Summary(); summary.Total != 1 || summary.Released != 1 || len(summary.Active) != 0 {
		t.Fatalf("summary after release = %#v", summary)
	}

	// Releasing frees the input for a new lease.
	l2, err := r.Acquire(HeldLease{LeaseID: "l2", ActionID: "a2", Kind: LeaseKindMouseButton, Code: 0})
	if err != nil {
		t.Fatalf("Acquire freed input: %v", err)
	}
	if l2.LeaseID != "l2" {
		t.Fatalf("unexpected lease: %#v", l2)
	}
	releasing, err := r.MarkReleasing(l2.LeaseID)
	if err != nil || releasing.State != LeaseStateReleasing {
		t.Fatalf("MarkReleasing = %#v err=%v", releasing, err)
	}
	if again, err := r.MarkReleasing(l2.LeaseID); err != nil || again.State != LeaseStateReleasing {
		t.Fatalf("idempotent MarkReleasing = %#v err=%v", again, err)
	}
	if _, changed, err := r.Release(l2.LeaseID); err != nil || !changed {
		t.Fatalf("Release from releasing = changed:%v err:%v", changed, err)
	}
	if _, err := r.MarkReleasing(l2.LeaseID); !errors.Is(err, ErrLeaseState) {
		t.Fatalf("MarkReleasing released = %v, want ErrLeaseState", err)
	}
	if _, err := r.FailRelease(l2.LeaseID, "boom"); !errors.Is(err, ErrLeaseState) {
		t.Fatalf("FailRelease released = %v, want ErrLeaseState", err)
	}

	// Failed release remains active, blocks the input, and can be retried.
	l3, err := r.Acquire(HeldLease{LeaseID: "l3", ActionID: "a3", Kind: LeaseKindKey, Code: 0x41})
	if err != nil {
		t.Fatalf("Acquire l3: %v", err)
	}
	failed, err := r.FailRelease(l3.LeaseID, "injector_busy")
	if err != nil || failed.State != LeaseStateFailed || failed.FailureReason != "injector_busy" {
		t.Fatalf("FailRelease = %#v err=%v", failed, err)
	}
	if _, err := r.Acquire(HeldLease{LeaseID: "l4", ActionID: "a4", Kind: LeaseKindKey, Code: 0x41}); !errors.Is(err, ErrInputAlreadyHeld) {
		t.Fatalf("failed lease did not reserve input: %v", err)
	}
	retried, changed, err := r.Release(l3.LeaseID)
	if err != nil || !changed || retried.State != LeaseStateReleased || retried.FailureReason != "" {
		t.Fatalf("Release failed lease = %#v changed=%v err=%v", retried, changed, err)
	}
}

func TestHeldInputRegistryReleaseAllOrderAndIdempotence(t *testing.T) {
	r := NewHeldInputRegistry()
	acquire := func(id string, kind LeaseKind, code int) {
		t.Helper()
		if _, err := r.Acquire(HeldLease{LeaseID: id, ActionID: "act", Kind: kind, Code: code, AcquiredAtUs: 1_000_000}); err != nil {
			t.Fatalf("Acquire %s: %v", id, err)
		}
	}
	// Acquisition order: Ctrl, Shift, key A, left mouse button, drag.
	acquire("mod-ctrl", LeaseKindModifier, 0x11)
	acquire("mod-shift", LeaseKindModifier, 0x10)
	acquire("key-a", LeaseKindKey, 0x41)
	acquire("mouse-left", LeaseKindMouseButton, 0)
	acquire("drag-1", LeaseKindDrag, 7)

	wantOrder := []string{"drag-1", "mouse-left", "key-a", "mod-shift", "mod-ctrl"}
	if got := leaseIDsFromLeases(r.ReleaseOrder()); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("ReleaseOrder = %v, want %v", got, wantOrder)
	}

	result := r.ReleaseAll()
	if got := leaseIDsFromLeases(result.Released); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("ReleaseAll order = %v, want %v", got, wantOrder)
	}
	if len(result.Failed) != 0 || len(result.Unknown) != 0 {
		t.Fatalf("unexpected failures: %#v", result)
	}
	for _, lease := range result.Released {
		if lease.State != LeaseStateReleased {
			t.Fatalf("lease %s state = %s", lease.LeaseID, lease.State)
		}
	}

	summary := r.Summary()
	if summary.Total != 5 || summary.Held != 0 || summary.Releasing != 0 || summary.Failed != 0 || summary.Released != 5 || len(summary.Active) != 0 {
		t.Fatalf("summary after ReleaseAll = %#v", summary)
	}

	second := r.ReleaseAll()
	if len(second.Released) != 0 || len(second.Failed) != 0 || len(second.Unknown) != 0 {
		t.Fatalf("second ReleaseAll was not idempotent: %#v", second)
	}

	// Failure/unknown reporting and retry.
	r2 := NewHeldInputRegistry()
	for _, lease := range []HeldLease{
		{LeaseID: "key-1", ActionID: "act", Kind: LeaseKindKey, Code: 1},
		{LeaseID: "button-1", ActionID: "act", Kind: LeaseKindMouseButton, Code: 2},
		{LeaseID: "mod-1", ActionID: "act", Kind: LeaseKindModifier, Code: 0x10},
	} {
		if _, err := r2.Acquire(lease); err != nil {
			t.Fatalf("Acquire %s: %v", lease.LeaseID, err)
		}
	}
	var attempted []string
	res := r2.ReleaseAllWith(func(lease HeldLease) error {
		attempted = append(attempted, lease.LeaseID)
		switch lease.LeaseID {
		case "key-1":
			return errors.New("injector_busy")
		case "button-1":
			return fmt.Errorf("mirror unavailable: %w", ErrUnknownReleaseState)
		default:
			return nil
		}
	})
	if want := []string{"button-1", "key-1", "mod-1"}; !reflect.DeepEqual(attempted, want) {
		t.Fatalf("attempt order = %v, want %v", attempted, want)
	}
	if len(res.Released) != 1 || res.Released[0].LeaseID != "mod-1" {
		t.Fatalf("unexpected released: %#v", res.Released)
	}
	if len(res.Failed) != 1 || res.Failed[0].LeaseID != "key-1" || res.Failed[0].State != LeaseStateFailed || res.Failed[0].FailureReason != "injector_busy" {
		t.Fatalf("failed = %#v", res.Failed)
	}
	if len(res.Unknown) != 1 || res.Unknown[0].LeaseID != "button-1" || res.Unknown[0].State != LeaseStateFailed || res.Unknown[0].FailureReason != "unknown_state" {
		t.Fatalf("unknown = %#v", res.Unknown)
	}
	summary2 := r2.Summary()
	if summary2.Failed != 2 || summary2.Released != 1 || summary2.Held != 0 || len(summary2.Active) != 2 {
		t.Fatalf("summary with failures = %#v", summary2)
	}
	if got := leaseIDsFromLeases(summary2.Active); !reflect.DeepEqual(got, []string{"button-1", "key-1"}) {
		t.Fatalf("active order = %v", got)
	}
	// Failed leases still reserve their physical input.
	if _, err := r2.Acquire(HeldLease{LeaseID: "key-1-new", ActionID: "act", Kind: LeaseKindKey, Code: 1}); !errors.Is(err, ErrInputAlreadyHeld) {
		t.Fatalf("failed lease input not reserved: %v", err)
	}

	// A retry releases all active (failed) leases and reports only the newly
	// released ones, in release order; the already released modifier is not
	// retried.
	attempted = nil
	retry := r2.ReleaseAllWith(func(lease HeldLease) error {
		attempted = append(attempted, lease.LeaseID)
		return nil
	})
	if want := []string{"button-1", "key-1"}; !reflect.DeepEqual(attempted, want) {
		t.Fatalf("retry attempt order = %v, want %v", attempted, want)
	}
	if want := []string{"button-1", "key-1"}; !reflect.DeepEqual(leaseIDsFromLeases(retry.Released), want) {
		t.Fatalf("retry released order = %v, want %v", leaseIDsFromLeases(retry.Released), want)
	}
	if len(retry.Failed) != 0 || len(retry.Unknown) != 0 {
		t.Fatalf("retry failures: %#v", retry)
	}
	third := r2.ReleaseAll()
	if len(third.Released) != 0 || len(third.Failed) != 0 || len(third.Unknown) != 0 {
		t.Fatalf("third ReleaseAll not idempotent: %#v", third)
	}
	summary3 := r2.Summary()
	if summary3.Released != 3 || summary3.Failed != 0 || len(summary3.Active) != 0 {
		t.Fatalf("summary after retry = %#v", summary3)
	}
}

func TestHeldInputRegistryReleaseAllAttemptPanicBecomesFailure(t *testing.T) {
	r := NewHeldInputRegistry()
	if _, err := r.Acquire(HeldLease{LeaseID: "l1", ActionID: "a1", Kind: LeaseKindKey, Code: 5}); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	res := r.ReleaseAllWith(func(HeldLease) error {
		panic("boom")
	})
	if len(res.Failed) != 1 || res.Failed[0].LeaseID != "l1" || !strings.Contains(res.Failed[0].FailureReason, "panicked") {
		t.Fatalf("panic result = %#v", res)
	}
	// The lease is not stuck: a nil-attempt retry releases it.
	final := r.ReleaseAll()
	if len(final.Released) != 1 || final.Released[0].LeaseID != "l1" {
		t.Fatalf("retry after panic = %#v", final)
	}
}

func TestHeldInputRegistryTTLExpiryAndListener(t *testing.T) {
	r := NewHeldInputRegistry()
	l1, err := r.Acquire(HeldLease{LeaseID: "l1", ActionID: "a1", Kind: LeaseKindKey, Code: 1, AcquiredAtUs: 1_000_000, TTLMs: 500})
	if err != nil {
		t.Fatalf("Acquire l1: %v", err)
	}
	l2, err := r.Acquire(HeldLease{LeaseID: "l2", ActionID: "a2", Kind: LeaseKindMouseButton, Code: 2, AcquiredAtUs: 1_100_000, TTLMs: 1000})
	if err != nil {
		t.Fatalf("Acquire l2: %v", err)
	}
	l3, err := r.Acquire(HeldLease{LeaseID: "l3", ActionID: "a3", Kind: LeaseKindModifier, Code: 0x10, AcquiredAtUs: 1_200_000, TTLMs: 250})
	if err != nil {
		t.Fatalf("Acquire l3: %v", err)
	}
	if l1.ExpiresAtUs() != 1_500_000 || l2.ExpiresAtUs() != 2_100_000 || l3.ExpiresAtUs() != 1_450_000 {
		t.Fatalf("unexpected expiry instants: %d %d %d", l1.ExpiresAtUs(), l2.ExpiresAtUs(), l3.ExpiresAtUs())
	}

	if got := r.Expired(1_449_999); len(got) != 0 {
		t.Fatalf("Expired before boundary = %#v", got)
	}
	if got := leaseIDsFromLeases(r.Expired(1_450_000)); !reflect.DeepEqual(got, []string{"l3"}) {
		t.Fatalf("Expired at l3 boundary = %v", got)
	}
	// Selection is pure and ordered by release order (non-modifiers first,
	// most recent first; modifiers last).
	want := []string{"l1", "l3"}
	if got := leaseIDsFromLeases(r.Expired(1_500_000)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Expired at l1 boundary = %v, want %v", got, want)
	}
	if got := leaseIDsFromLeases(r.Expired(1_500_000)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Expired mutated state: %v", got)
	}
	if summary := r.Summary(); summary.Held != 3 || summary.Releasing != 0 {
		t.Fatalf("Expired mutated summary: %#v", summary)
	}

	var mu sync.Mutex
	var listener1, listener2 []LeaseExpiredEvent
	unsub1 := r.OnLeaseExpired(func(ev LeaseExpiredEvent) {
		mu.Lock()
		listener1 = append(listener1, ev)
		mu.Unlock()
	})
	unsub2 := r.OnLeaseExpired(func(ev LeaseExpiredEvent) {
		mu.Lock()
		listener2 = append(listener2, ev)
		mu.Unlock()
	})

	affected := r.ExpireDue(1_499_999)
	if got := leaseIDsFromLeases(affected); !reflect.DeepEqual(got, []string{"l3"}) {
		t.Fatalf("ExpireDue at 1_499_999 = %v", got)
	}
	affected = r.ExpireDue(1_500_000)
	if got := leaseIDsFromLeases(affected); !reflect.DeepEqual(got, []string{"l1"}) {
		t.Fatalf("ExpireDue at 1_500_000 = %v", got)
	}
	for _, lease := range affected {
		if lease.State != LeaseStateReleasing {
			t.Fatalf("expired lease state = %s, want releasing", lease.State)
		}
	}
	// Repeated ExpireDue does not re-emit for releasing leases.
	if got := r.ExpireDue(1_500_000); len(got) != 0 {
		t.Fatalf("second ExpireDue = %#v", got)
	}

	mu.Lock()
	if len(listener1) != 2 || len(listener2) != 2 {
		t.Fatalf("listener counts = %d/%d", len(listener1), len(listener2))
	}
	if listener1[0].Lease.LeaseID != "l3" || listener1[0].NowUs != 1_499_999 || listener1[1].Lease.LeaseID != "l1" || listener1[1].NowUs != 1_500_000 {
		t.Fatalf("listener1 events = %#v", listener1)
	}
	mu.Unlock()

	if summary := r.Summary(); summary.Held != 1 || summary.Releasing != 2 || summary.Released != 0 {
		t.Fatalf("summary after expiry = %#v", summary)
	}
	// Guardian completes releases.
	if _, changed, err := r.Release("l1"); err != nil || !changed {
		t.Fatalf("Release l1: changed=%v err=%v", changed, err)
	}
	if _, changed, err := r.Release("l3"); err != nil || !changed {
		t.Fatalf("Release l3: changed=%v err=%v", changed, err)
	}

	// Unsubscribe listener1; only listener2 sees l2 expire.
	unsub1()
	unsub1() // idempotent
	if got := leaseIDsFromLeases(r.ExpireDue(2_099_999)); len(got) != 0 {
		t.Fatalf("ExpireDue before l2 boundary = %v", got)
	}
	if got := leaseIDsFromLeases(r.ExpireDue(2_100_000)); !reflect.DeepEqual(got, []string{"l2"}) {
		t.Fatalf("ExpireDue at l2 boundary = %v", got)
	}
	if _, err := r.FailRelease("l2", "guardian_failed"); err != nil {
		t.Fatalf("FailRelease l2: %v", err)
	}
	mu.Lock()
	if len(listener1) != 2 || len(listener2) != 3 || listener2[2].Lease.LeaseID != "l2" {
		t.Fatalf("listeners after unsubscribe = %d/%d %#v", len(listener1), len(listener2), listener2)
	}
	mu.Unlock()
	unsub2()
	if got := r.ExpireDue(99_000_000); len(got) != 0 {
		t.Fatalf("ExpireDue after unsub/release = %#v", got)
	}
	summary := r.Summary()
	if summary.Held != 0 || summary.Releasing != 0 || summary.Released != 2 || summary.Failed != 1 {
		t.Fatalf("final summary = %#v", summary)
	}
}

func TestHeldInputRegistryConcurrentSafety(t *testing.T) {
	t.Run("duplicate input race", func(t *testing.T) {
		r := NewHeldInputRegistry()
		var successes atomic.Int32
		var winner atomic.Value
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				lease, err := r.Acquire(HeldLease{
					LeaseID:      fmt.Sprintf("dup-%d", i),
					ActionID:     "act",
					Kind:         LeaseKindKey,
					Code:         42,
					AcquiredAtUs: int64(i),
				})
				if err == nil {
					successes.Add(1)
					winner.Store(lease.LeaseID)
					return
				}
				if !errors.Is(err, ErrInputAlreadyHeld) {
					t.Errorf("unexpected error: %v", err)
				}
			}(i)
		}
		wg.Wait()
		if successes.Load() != 1 {
			t.Fatalf("successes = %d, want 1", successes.Load())
		}
		id, _ := winner.Load().(string)
		if _, changed, err := r.Release(id); err != nil || !changed {
			t.Fatalf("release winner: changed=%v err=%v", changed, err)
		}
		if _, err := r.Acquire(HeldLease{LeaseID: "after", ActionID: "act", Kind: LeaseKindKey, Code: 42}); err != nil {
			t.Fatalf("acquire after release: %v", err)
		}
	})

	t.Run("concurrent acquire release snapshot", func(t *testing.T) {
		r := NewHeldInputRegistry()
		const goroutines = 16
		const iterations = 50
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < iterations; i++ {
					id := fmt.Sprintf("g%d-i%d", g, i)
					code := g*1000 + i
					if _, err := r.Acquire(HeldLease{LeaseID: id, ActionID: "act", Kind: LeaseKindKey, Code: code, AcquiredAtUs: int64(i)}); err != nil {
						t.Errorf("Acquire %s: %v", id, err)
						return
					}
					_ = r.Summary()
					_ = r.ReleaseOrder()
					if i%7 == 0 {
						_ = r.ReleaseAll()
					}
					if _, _, err := r.Release(id); err != nil {
						t.Errorf("Release %s: %v", id, err)
						return
					}
				}
			}(g)
		}
		wg.Wait()
		_ = r.ReleaseAll()
		summary := r.Summary()
		if summary.Total != goroutines*iterations || summary.Held != 0 || summary.Releasing != 0 || summary.Failed != 0 || summary.Released != summary.Total || len(summary.Active) != 0 {
			t.Fatalf("final summary = %#v", summary)
		}
	})

	t.Run("concurrent expire due emits once per lease", func(t *testing.T) {
		r := NewHeldInputRegistry()
		const leases = 80
		for i := 0; i < leases; i++ {
			if _, err := r.Acquire(HeldLease{
				LeaseID:      fmt.Sprintf("ttl-%d", i),
				ActionID:     "act",
				Kind:         LeaseKindKey,
				Code:         i,
				AcquiredAtUs: 0,
				TTLMs:        1,
			}); err != nil {
				t.Fatalf("Acquire %d: %v", i, err)
			}
		}
		var seen atomic.Int32
		r.OnLeaseExpired(func(LeaseExpiredEvent) { seen.Add(1) })
		var wg sync.WaitGroup
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					_ = r.ExpireDue(1_000_000)
					_ = r.Summary()
				}
			}()
		}
		wg.Wait()
		if got := seen.Load(); got != leases {
			t.Fatalf("listener events = %d, want %d", got, leases)
		}
		res := r.ReleaseAll()
		if len(res.Released) != leases {
			t.Fatalf("released = %d, want %d", len(res.Released), leases)
		}
	})
}
