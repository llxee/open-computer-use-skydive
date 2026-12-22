package realtimelink

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

type fakeBackend struct {
	mu        sync.Mutex
	inputs    []string
	cancelN   int
	snapshot  agentbackend.StatusSnapshot
	submitErr error
	cancelErr error
	eventsCh  chan agentbackend.StatusEvent
}

func (b *fakeBackend) SubmitInput(ctx context.Context, input string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.submitErr != nil {
		return b.submitErr
	}
	b.inputs = append(b.inputs, input)
	return nil
}
func (b *fakeBackend) Cancel(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cancelN++
	return b.cancelErr
}
func (b *fakeBackend) Status() agentbackend.StatusSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshot
}
func (b *fakeBackend) Subscribe() (<-chan agentbackend.StatusEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.eventsCh == nil {
		b.eventsCh = make(chan agentbackend.StatusEvent)
	}
	return b.eventsCh, func() {}
}
func (b *fakeBackend) Close(ctx context.Context) error { return nil }

func TestBackendTaskOperatorMapsSubmitCancelStatusAndResults(t *testing.T) {
	backend := &fakeBackend{}
	backend.snapshot = agentbackend.StatusSnapshot{
		State:        agentbackend.StateAwaitingConsent,
		TurnStatus:   agentbackend.TurnStatusRunning,
		QueuedInputs: 2,
	}
	turnResults := make(chan agentbackend.TurnResult, 4)
	op, err := NewBackendTaskOperator(backend, turnResults)
	if err != nil {
		t.Fatalf("NewBackendTaskOperator: %v", err)
	}
	t.Cleanup(op.Close)

	if err := op.SubmitTask(context.Background(), "do the thing"); err != nil {
		t.Fatalf("SubmitTask: %v", err)
	}
	if err := op.CancelTask(context.Background()); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	backend.mu.Lock()
	if len(backend.inputs) != 1 || backend.inputs[0] != "do the thing" || backend.cancelN != 1 {
		t.Fatalf("backend calls = inputs=%v cancelN=%d", backend.inputs, backend.cancelN)
	}
	backend.mu.Unlock()

	status := op.Status()
	if status.State != string(agentbackend.StateAwaitingConsent) ||
		status.TurnStatus != string(agentbackend.TurnStatusRunning) ||
		status.QueuedInputs != 2 || !status.AwaitingConsent || status.HasActiveAction {
		t.Fatalf("status = %+v", status)
	}
	backend.mu.Lock()
	backend.snapshot = agentbackend.StatusSnapshot{State: agentbackend.StateActing, TurnStatus: agentbackend.TurnStatusRunning}
	backend.mu.Unlock()
	status = op.Status()
	if !status.HasActiveAction || status.AwaitingConsent {
		t.Fatalf("acting status = %+v", status)
	}

	turnResults <- agentbackend.TurnResult{TurnID: 1, Status: agentbackend.TurnStatusCompleted, FinalAnswer: "finished"}
	select {
	case got := <-op.Results():
		if got.Status != TaskStatusCompleted || got.FinalAnswer != "finished" || got.ErrorCode != "" {
			t.Fatalf("completed result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for completed result")
	}

	turnResults <- agentbackend.TurnResult{
		TurnID: 2, Status: agentbackend.TurnStatusFailed,
		Error: &agentbackend.AgentError{Code: agentbackend.CodeProviderError, Message: "provider boom"},
	}
	select {
	case got := <-op.Results():
		if got.Status != TaskStatusFailed || got.ErrorCode != string(agentbackend.CodeProviderError) || got.ErrorMessage != "provider boom" {
			t.Fatalf("failed result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for failed result")
	}

	turnResults <- agentbackend.TurnResult{TurnID: 3, Status: agentbackend.TurnStatusCancelled}
	select {
	case got := <-op.Results():
		if got.Status != TaskStatusCancelled {
			t.Fatalf("cancelled result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cancelled result")
	}

	turnResults <- agentbackend.TurnResult{TurnID: 4, Status: agentbackend.TurnStatusSuperseded}
	select {
	case got := <-op.Results():
		if got.Status != TaskStatusCancelled {
			t.Fatalf("superseded result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for superseded result")
	}

	op.Close()
	op.Close() // idempotent
	select {
	case _, ok := <-op.Results():
		if ok {
			// Drain any buffered result, but the channel must eventually close.
			select {
			case _, ok := <-op.Results():
				if ok {
					t.Fatal("results channel stayed open after Close")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for results channel close")
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for results channel close")
	}
}

func TestBackendTaskOperatorValidationAndErrors(t *testing.T) {
	if _, err := NewBackendTaskOperator(nil, make(chan agentbackend.TurnResult)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil backend error = %v", err)
	}
	if _, err := NewBackendTaskOperator(&fakeBackend{}, nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil results error = %v", err)
	}
	backend := &fakeBackend{submitErr: errors.New("submit failed"), cancelErr: errors.New("cancel failed")}
	op, err := NewBackendTaskOperator(backend, make(chan agentbackend.TurnResult, 1))
	if err != nil {
		t.Fatalf("NewBackendTaskOperator: %v", err)
	}
	defer op.Close()
	if err := op.SubmitTask(context.Background(), "x"); err == nil {
		t.Fatal("SubmitTask error = nil, want error")
	}
	if err := op.CancelTask(context.Background()); err == nil {
		t.Fatal("CancelTask error = nil, want error")
	}
}
