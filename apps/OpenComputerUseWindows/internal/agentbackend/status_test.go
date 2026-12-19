package agentbackend

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStatusSnapshotsEventsAndLatestSubscriber(t *testing.T) {
	callbackCh := make(chan StatusEvent, 64)
	b, _, provider, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.EventOptions.Callback = func(ev StatusEvent) {
			callbackCh <- ev
		}
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{SnapshotID: "snap_status", Text: "status page content"}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{FinalAnswer: "status answer"}, nil
		}
	})
	initial := b.Status()
	if initial.Version != StatusSchemaVersion || initial.State != StateIdle || initial.TurnStatus != TurnStatusIdle {
		t.Fatalf("initial status = %+v", initial)
	}
	if initial.TurnPolicy != TurnPolicyInterrupt || initial.Revision == 0 {
		t.Fatalf("initial policy/revision = %+v", initial)
	}

	activeCh, unsubActive := b.Subscribe()
	defer unsubActive()
	latestCh, unsubLatest := b.Subscribe()
	defer unsubLatest()

	if err := b.SubmitInput(context.Background(), "hello status"); err != nil {
		t.Fatal(err)
	}
	doneEv := waitEvent(t, activeCh, "done event", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateDone
	})
	if doneEv.Kind != EventTurnCompleted || doneEv.Version != StatusSchemaVersion {
		t.Fatalf("done event = %+v", doneEv)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})

	// The unread subscriber must still receive the latest event without
	// blocking the backend (non-blocking latest semantics).
	latestEv := waitEvent(t, latestCh, "latest done event", func(ev StatusEvent) bool {
		return ev.Snapshot.State == StateDone
	})
	if latestEv.Snapshot.TurnID != doneEv.Snapshot.TurnID {
		t.Fatalf("latest event snapshot mismatch: %+v vs %+v", latestEv, doneEv)
	}

	// Callback must eventually observe the coalesced final snapshot.
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	sawDone := false
	for !sawDone {
		select {
		case ev := <-callbackCh:
			if ev.Snapshot.State == StateDone {
				sawDone = true
			}
		case <-deadline.C:
			t.Fatal("callback did not observe done snapshot")
		}
	}

	final := b.Status()
	if final.Revision <= initial.Revision {
		t.Fatalf("revision did not advance: %d -> %d", initial.Revision, final.Revision)
	}
	if final.ModelDisplayName != "Fake Model" || final.Usage.TurnsCompleted != 1 || final.Usage.ProviderSteps != 1 {
		t.Fatalf("final status = %+v", final)
	}
	checkNoLeak(t, "status snapshot", final, []string{"hello status", "status page content", "status answer"})
	checkNoLeak(t, "status events", []StatusEvent{doneEv, latestEv}, []string{"hello status", "status page content", "status answer"})
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d", provider.callCount())
	}
	raw, err := json.Marshal(final)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if !strings.Contains(string(raw), `"state":"done"`) {
		t.Fatalf("snapshot JSON missing state: %s", raw)
	}

	// Unsubscribe closes the channel.
	ch, unsub := b.Subscribe()
	unsub()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case _, ok := <-ch:
		if ok {
			// A buffered event could theoretically be present; drain until close.
			for ok {
				select {
				case _, ok = <-ch:
				case <-timer.C:
					t.Fatal("unsubscribed channel was not closed")
				}
			}
		}
	case <-timer.C:
		t.Fatal("unsubscribed channel was not closed")
	}
}

func TestClosedBackendStatusAndSubscribe(t *testing.T) {
	b, _, _, _ := newTestBackend(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ch, unsub := b.Subscribe()
	defer unsub()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("expected closed subscription channel after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out reading closed subscription channel")
	}
	if snap := b.Status(); snap.Version != StatusSchemaVersion {
		t.Fatalf("status after close = %+v", snap)
	}
}
