package realtimelink

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

// BackendTaskOperator adapts the existing agentbackend AgentBackend to the
// bridge's narrow TaskOperator interface. The host must create the backend
// with an OnTurnResult callback feeding turnResults (typically a buffered
// channel), then pass that same channel here. Close stops the adapter's pump
// goroutine; it does not close the backend.
type BackendTaskOperator struct {
	backend   agentbackend.AgentBackend
	source    <-chan agentbackend.TurnResult
	results   chan TaskResult
	stop      chan struct{}
	closeOnce sync.Once
}

var _ TaskOperator = (*BackendTaskOperator)(nil)

// NewBackendTaskOperator starts a result pump mapping agentbackend turn
// results to bounded bridge TaskResults.
func NewBackendTaskOperator(backend agentbackend.AgentBackend, turnResults <-chan agentbackend.TurnResult) (*BackendTaskOperator, error) {
	if backend == nil {
		return nil, fmt.Errorf("%w: backend is required", ErrInvalidConfig)
	}
	if turnResults == nil {
		return nil, fmt.Errorf("%w: turn result channel is required", ErrInvalidConfig)
	}
	op := &BackendTaskOperator{
		backend: backend,
		source:  turnResults,
		results: make(chan TaskResult, 8),
		stop:    make(chan struct{}),
	}
	go op.pump()
	return op, nil
}

func (o *BackendTaskOperator) SubmitTask(ctx context.Context, objective string) error {
	return o.backend.SubmitInput(ctx, objective)
}

func (o *BackendTaskOperator) CancelTask(ctx context.Context) error {
	return o.backend.Cancel(ctx)
}

func (o *BackendTaskOperator) Status() TaskStatus {
	snap := o.backend.Status()
	return TaskStatus{
		State:           string(snap.State),
		TurnStatus:      string(snap.TurnStatus),
		QueuedInputs:    snap.QueuedInputs,
		AwaitingConsent: snap.State == agentbackend.StateAwaitingConsent,
		HasActiveAction: snap.State == agentbackend.StateActing,
	}
}

func (o *BackendTaskOperator) Results() <-chan TaskResult {
	return o.results
}

// Close stops the result pump. It is safe to call more than once.
func (o *BackendTaskOperator) Close() {
	o.closeOnce.Do(func() { close(o.stop) })
}

func (o *BackendTaskOperator) pump() {
	defer close(o.results)
	for {
		select {
		case <-o.stop:
			return
		case res, ok := <-o.source:
			if !ok {
				return
			}
			mapped := mapTurnResult(res)
			select {
			case o.results <- mapped:
			case <-o.stop:
				return
			}
		}
	}
}

func mapTurnResult(res agentbackend.TurnResult) TaskResult {
	status := TaskStatusFailed
	switch res.Status {
	case agentbackend.TurnStatusCompleted:
		status = TaskStatusCompleted
	case agentbackend.TurnStatusFailed:
		status = TaskStatusFailed
	case agentbackend.TurnStatusCancelled, agentbackend.TurnStatusSuperseded:
		status = TaskStatusCancelled
	default:
		if raw := strings.ToLower(strings.TrimSpace(string(res.Status))); raw != "" {
			status = raw
		}
	}
	out := TaskResult{
		Status:      status,
		FinalAnswer: res.FinalAnswer,
	}
	if res.Error != nil {
		out.ErrorCode = string(res.Error.Code)
		out.ErrorMessage = res.Error.Message
	}
	return out
}
