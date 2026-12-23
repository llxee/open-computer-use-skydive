package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

type actionMapping struct {
	agentID    string
	runtimeID  string
	streamID   string
	actionType agentbackend.ActionType
	ready      chan struct{}
	readyOnce  sync.Once
	dispatched bool
	done       bool
}

type wireAction struct {
	Type   agentbackend.ActionType `json:"type"`
	Target map[string]any          `json:"target,omitempty"`
	Params map[string]any          `json:"params,omitempty"`
}

type actionsAppendParams struct {
	StreamID  string `json:"streamId"`
	AppendSeq int    `json:"appendSeq"`
	Delta     string `json:"delta"`
}

type actionsFinishParams struct {
	StreamID       string `json:"streamId"`
	FinalAppendSeq int    `json:"finalAppendSeq"`
}

type actionsCancelParams struct {
	CommandID string `json:"commandId"`
	ActionID  string `json:"actionId"`
	Reason    string `json:"reason,omitempty"`
}

func encodeWireAction(action agentbackend.Action) (string, error) {
	if action.Type == "" {
		return "", invalidParamsf("action.type is required")
	}
	if !utf8.ValidString(string(action.Type)) {
		return "", invalidUnicodef("action.type is not valid UTF-8")
	}
	if err := validateUTF8Value(action.Target, 0); err != nil {
		return "", err
	}
	if err := validateUTF8Value(action.Params, 0); err != nil {
		return "", err
	}
	wire := wireAction{Type: action.Type}
	if len(action.Target) > 0 {
		wire.Target = action.Target
	}
	if len(action.Params) > 0 {
		wire.Params = action.Params
	}
	line, err := json.Marshal(wire)
	if err != nil {
		return "", &Error{
			Code:    CodeInvalidParams,
			Message: "action cannot be serialized as JSON",
			Err:     joinCause(ErrInvalidParams, err),
		}
	}
	if !utf8.Valid(line) {
		return "", invalidUnicodef("serialized action is not valid UTF-8")
	}
	if bytes.ContainsAny(line, "\r\n") {
		return "", invalidParamsf("serialized action contains a raw newline")
	}
	return string(line), nil
}

func validateUTF8Value(v any, depth int) error {
	if depth > 32 {
		return invalidParamsf("action value nesting exceeds 32 levels")
	}
	if v == nil {
		return nil
	}
	return validateUTF8Reflect(reflect.ValueOf(v), depth)
}

func validateUTF8Reflect(rv reflect.Value, depth int) error {
	if depth > 32 {
		return invalidParamsf("action value nesting exceeds 32 levels")
	}
	if !rv.IsValid() {
		return nil
	}
	switch rv.Kind() {
	case reflect.Interface, reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return validateUTF8Reflect(rv.Elem(), depth+1)
	case reflect.String:
		if !utf8.ValidString(rv.String()) {
			return invalidUnicodef("action contains invalid UTF-8")
		}
		return nil
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		iter := rv.MapRange()
		for iter.Next() {
			key := iter.Key()
			if key.Kind() != reflect.String {
				return invalidParamsf("action map keys must be strings")
			}
			if !utf8.ValidString(key.String()) {
				return invalidUnicodef("action contains invalid UTF-8")
			}
			if err := validateUTF8Reflect(iter.Value(), depth+1); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		for i := 0; i < rv.Len(); i++ {
			if err := validateUTF8Reflect(rv.Index(i), depth+1); err != nil {
				return err
			}
		}
		return nil
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return nil
	default:
		return invalidParamsf("action contains an unsupported value type")
	}
}

// preDispatchFailure maps a failure that happened before any action bytes were
// sent into the agentbackend contract's failed/not_started result.
func preDispatchFailure(actionID string, err error) agentbackend.ActionResult {
	code := ErrorCode(err)
	if code == "" {
		code = CodeInvalidParams
	}
	return agentbackend.ActionResult{
		ActionID:     actionID,
		Status:       agentbackend.ActionStatusFailed,
		Delivery:     agentbackend.DeliveryNotStarted,
		ErrorCode:    code,
		ErrorMessage: localstate.RedactText(err.Error(), 256),
	}
}

func (a *AgentRuntimeAdapter) prepareAction(action agentbackend.Action) (*actionMapping, error) {
	if action.ID == "" {
		return nil, invalidParamsf("action.id is required")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, closedf("adapter is closed")
	}
	if existing := a.actionsByAgent[action.ID]; existing != nil {
		return nil, invalidParamsf("action id was already submitted")
	}
	a.nextStream++
	streamID := fmt.Sprintf("%s-%d", a.opts.StreamPrefix, a.nextStream)
	runtimeID := streamID + ":0"
	mapping := &actionMapping{
		agentID:    action.ID,
		runtimeID:  runtimeID,
		streamID:   streamID,
		actionType: action.Type,
		ready:      make(chan struct{}),
	}
	a.actionsByAgent[action.ID] = mapping
	a.actionsByRuntime[runtimeID] = mapping
	return mapping, nil
}

// rejectedAppendResult recognizes a deterministic runtime rejection of the
// action line during actions.append schema validation. The action was not
// queued or dispatched, so callers may safely continue after a failed/not_started
// result. Transport/context/malformed errors remain uncertain errors.
func rejectedAppendResult(actionID string, err error) (agentbackend.ActionResult, bool) {
	var rpcErr *pipeRPCError
	if !errors.As(err, &rpcErr) || rpcErr == nil || rpcErr.Data == nil ||
		rpcErr.ErrorCode() != "protocol/invalid_params" || !strings.EqualFold(strings.TrimSpace(rpcErr.Message), "Invalid action line") {
		return agentbackend.ActionResult{}, false
	}
	message := "invalid action line"
	if rpcErr.Data.Details != nil {
		if field, ok := rpcErr.Data.Details["field"].(string); ok && field != "" && len(field) <= 128 {
			message += " field=" + field
		}
		if reason, ok := rpcErr.Data.Details["reason"].(string); ok && reason != "" && len(reason) <= 128 {
			message += " reason=" + reason
		}
	}
	return agentbackend.ActionResult{
		ActionID:     actionID,
		Status:       agentbackend.ActionStatusFailed,
		Delivery:     agentbackend.DeliveryNotStarted,
		ErrorCode:    "protocol/invalid_params",
		ErrorMessage: localstate.RedactText(message, 256),
	}, true
}

func (a *AgentRuntimeAdapter) completeDispatch(m *actionMapping, dispatched bool) {
	if m == nil {
		return
	}
	a.mu.Lock()
	m.dispatched = dispatched
	a.mu.Unlock()
	m.readyOnce.Do(func() { close(m.ready) })
}

func (a *AgentRuntimeAdapter) removeMapping(m *actionMapping) {
	if m == nil {
		return
	}
	a.mu.Lock()
	if a.actionsByAgent[m.agentID] == m {
		delete(a.actionsByAgent, m.agentID)
	}
	if a.actionsByRuntime[m.runtimeID] == m {
		delete(a.actionsByRuntime, m.runtimeID)
	}
	a.mu.Unlock()
}

// noteNotification marks in-flight mappings done when a final action.result is
// observed so later CancelAction calls become no-ops.
func (a *AgentRuntimeAdapter) noteNotification(n Notification) {
	if normalizeNotificationMethod(n.Method) != "action.result" {
		return
	}
	obj, err := decodeJSONObject(n.Params)
	if err != nil {
		return
	}
	runtimeID, present, err := jsonString(obj, "actionId")
	if err != nil || !present || runtimeID == "" {
		return
	}
	a.mu.Lock()
	if m := a.actionsByRuntime[runtimeID]; m != nil {
		m.done = true
	}
	a.mu.Unlock()
}

// SubmitAction serializes the structured action as one NDJSON line and sends
// it through a fresh single-action stream using actions.append (appendSeq 0)
// followed by actions.finish (finalAppendSeq 0). It then waits for the
// matching notifications/action.result or notifications/consent.required
// notification. Pre-dispatch failures are reported as failed/not_started
// results; errors after append was attempted are returned as errors so the
// caller treats delivery as uncertain and never retries automatically.
func (a *AgentRuntimeAdapter) SubmitAction(ctx context.Context, action agentbackend.Action) (agentbackend.ActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a.isClosed() {
		return preDispatchFailure(action.ID, closedf("adapter is closed")), nil
	}
	line, err := encodeWireAction(action)
	if err != nil {
		return preDispatchFailure(action.ID, err), nil
	}
	hub, err := a.ensureHub()
	if err != nil {
		return preDispatchFailure(action.ID, err), nil
	}
	mapping, err := a.prepareAction(action)
	if err != nil {
		return preDispatchFailure(action.ID, err), nil
	}
	waiterID, waiterCh, ok := hub.addWaiter(mapping.runtimeID)
	if !ok {
		a.removeMapping(mapping)
		a.completeDispatch(mapping, false)
		return preDispatchFailure(action.ID, closedf("notification stream is closed")), nil
	}
	defer hub.removeWaiter(mapping.runtimeID, waiterID)

	appendRaw, err := a.callRaw(ctx, "actions.append", actionsAppendParams{
		StreamID:  mapping.streamID,
		AppendSeq: 0,
		Delta:     line + "\n",
	})
	if err != nil {
		if rejected, ok := rejectedAppendResult(action.ID, err); ok {
			// The runtime rejected the action line during schema validation
			// before queuing it, so delivery is definitely not_started; no
			// action.result notification will arrive for this mapping.
			a.completeDispatch(mapping, false)
			a.removeMapping(mapping)
			return rejected, nil
		}
		a.completeDispatch(mapping, true)
		return agentbackend.ActionResult{}, err
	}
	if err := decodeAppendResponse(appendRaw); err != nil {
		a.completeDispatch(mapping, true)
		return agentbackend.ActionResult{}, err
	}

	finishRaw, err := a.callRaw(ctx, "actions.finish", actionsFinishParams{
		StreamID:       mapping.streamID,
		FinalAppendSeq: 0,
	})
	if err != nil {
		a.completeDispatch(mapping, true)
		// The runtime may start executing a complete action line as soon as
		// actions.append is accepted. If that fast preflight fails (for
		// example action/snapshot_expired or action/stale_target), the runtime
		// sends notifications/action.result and closes the stream with an
		// error; the subsequent actions.finish then returns invalid_stream.
		// Prefer the authoritative action.result over a transport error so a
		// definitely not-started preflight failure is not misreported as an
		// uncertain write delivery.
		result, handled, notifyErr := a.waitForActionNotification(ctx, waiterCh, action.ID, 250*time.Millisecond)
		if notifyErr != nil {
			return agentbackend.ActionResult{}, notifyErr
		}
		if handled {
			return result, nil
		}
		return agentbackend.ActionResult{}, err
	}
	if err := decodeFinishResponse(finishRaw, mapping.streamID); err != nil {
		a.completeDispatch(mapping, true)
		return agentbackend.ActionResult{}, err
	}
	a.completeDispatch(mapping, true)

	for {
		select {
		case <-ctx.Done():
			return agentbackend.ActionResult{}, ctx.Err()
		case n, ok := <-waiterCh:
			if !ok {
				return agentbackend.ActionResult{}, &Error{
					Code:    CodeClosed,
					Message: "notification stream closed while awaiting action result",
					Err:     joinCause(ErrClosed, nil),
				}
			}
			result, handled, err := a.parseActionWaitNotification(action.ID, n)
			if err != nil {
				return agentbackend.ActionResult{}, err
			}
			if handled {
				return result, nil
			}
		}
	}
}

func (a *AgentRuntimeAdapter) parseActionWaitNotification(actionID string, n Notification) (agentbackend.ActionResult, bool, error) {
	switch normalizeNotificationMethod(n.Method) {
	case "action.result":
		result, err := a.parseActionResultNotification(n)
		if err != nil {
			return agentbackend.ActionResult{}, false, err
		}
		result.ActionID = actionID
		return result, true, nil
	case "consent.required":
		consent, err := a.parseConsentRequired(n)
		if err != nil {
			return agentbackend.ActionResult{}, false, err
		}
		consent.ActionID = actionID
		return agentbackend.ActionResult{
			ActionID: actionID,
			Status:   agentbackend.ActionStatusAwaitingConsent,
			Delivery: agentbackend.DeliveryNotStarted,
			Consent:  consent,
		}, true, nil
	default:
		return agentbackend.ActionResult{}, false, nil
	}
}

// waitForActionNotification gives the notification hub a short bounded grace
// window to surface a result that the runtime sent immediately before a
// finish RPC error. It returns handled=false when no action/consent
// notification arrives before timeout.
func (a *AgentRuntimeAdapter) waitForActionNotification(ctx context.Context, waiterCh <-chan Notification, actionID string, timeout time.Duration) (agentbackend.ActionResult, bool, error) {
	if timeout <= 0 {
		return agentbackend.ActionResult{}, false, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return agentbackend.ActionResult{}, false, ctx.Err()
		case n, ok := <-waiterCh:
			if !ok {
				return agentbackend.ActionResult{}, false, nil
			}
			result, handled, err := a.parseActionWaitNotification(actionID, n)
			if err != nil {
				return agentbackend.ActionResult{}, true, err
			}
			if handled {
				return result, true, nil
			}
		case <-timer.C:
			return agentbackend.ActionResult{}, false, nil
		}
	}
}

// CancelAction maps an agent action ID to its runtime action ID and calls
// actions.cancel. Unknown or already-finished actions are no-ops. If the
// action is still being dispatched it waits for dispatch readiness first so
// the cancel cannot race ahead of actions.append.
func (a *AgentRuntimeAdapter) CancelAction(ctx context.Context, actionID string, reason string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if actionID == "" {
		return nil
	}
	a.mu.Lock()
	mapping := a.actionsByAgent[actionID]
	if mapping == nil {
		a.mu.Unlock()
		return nil
	}
	ready := mapping.ready
	a.mu.Unlock()

	select {
	case <-ready:
	case <-ctx.Done():
		return ctx.Err()
	}

	a.mu.Lock()
	current := a.actionsByAgent[actionID]
	if current != mapping || !mapping.dispatched || mapping.done {
		a.mu.Unlock()
		return nil
	}
	runtimeID := mapping.runtimeID
	a.mu.Unlock()

	cleanReason := localstate.RedactText(strings.TrimSpace(reason), 128)
	raw, err := a.callRaw(ctx, "actions.cancel", actionsCancelParams{
		CommandID: "cancel-" + runtimeID,
		ActionID:  runtimeID,
		Reason:    cleanReason,
	})
	if err != nil {
		if isUnknownActionError(err) {
			return nil
		}
		return err
	}
	return decodeCancelResponse(raw)
}

func isUnknownActionError(err error) bool {
	return errorChainContains(err, "unknown_action", "unknown_stream")
}

func errorChainContains(err error, needles ...string) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	switch unwrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, inner := range unwrapped.Unwrap() {
			if errorChainContains(inner, needles...) {
				return true
			}
		}
	case interface{ Unwrap() error }:
		return errorChainContains(unwrapped.Unwrap(), needles...)
	}
	return false
}

func decodeAppendResponse(raw json.RawMessage) error {
	var resp struct {
		AcceptedAppendSeq *int `json:"acceptedAppendSeq"`
		ParsedCount       *int `json:"parsedCount"`
		QueueDepth        *int `json:"queueDepth"`
	}
	if err := decodeJSONInto(raw, &resp, "actions.append response"); err != nil {
		return err
	}
	if resp.AcceptedAppendSeq != nil && *resp.AcceptedAppendSeq != 0 {
		return malformedf("actions.append acceptedAppendSeq must be 0")
	}
	if resp.ParsedCount != nil && *resp.ParsedCount < 1 {
		return malformedf("actions.append parsedCount must be >= 1")
	}
	if resp.QueueDepth != nil && *resp.QueueDepth < 0 {
		return malformedf("actions.append queueDepth must not be negative")
	}
	return nil
}

func decodeFinishResponse(raw json.RawMessage, streamID string) error {
	var resp struct {
		StreamID          *string `json:"streamId"`
		State             *string `json:"state"`
		AcceptedAppendSeq *int    `json:"acceptedAppendSeq"`
		FinalAppendSeq    *int    `json:"finalAppendSeq"`
		ParsedCount       *int    `json:"parsedCount"`
		QueueDepth        *int    `json:"queueDepth"`
	}
	if err := decodeJSONInto(raw, &resp, "actions.finish response"); err != nil {
		return err
	}
	if resp.StreamID != nil && *resp.StreamID != streamID {
		return malformedf("actions.finish response streamId does not match the submitted stream")
	}
	if resp.State != nil && *resp.State != "finished" {
		return malformedf("actions.finish response state must be finished")
	}
	if resp.AcceptedAppendSeq != nil && *resp.AcceptedAppendSeq != 0 {
		return malformedf("actions.finish acceptedAppendSeq must be 0")
	}
	if resp.FinalAppendSeq != nil && *resp.FinalAppendSeq != 0 {
		return malformedf("actions.finish finalAppendSeq must be 0")
	}
	if resp.ParsedCount != nil && *resp.ParsedCount < 1 {
		return malformedf("actions.finish parsedCount must be >= 1")
	}
	if resp.QueueDepth != nil && *resp.QueueDepth < 0 {
		return malformedf("actions.finish queueDepth must not be negative")
	}
	return nil
}

func decodeCancelResponse(raw json.RawMessage) error {
	var resp struct {
		CancelledActionIDs []string          `json:"cancelledActionIds"`
		InFlightActionID   *string           `json:"inFlightActionId"`
		ReleasedHeldInputs []json.RawMessage `json:"releasedHeldInputs"`
	}
	return decodeJSONInto(raw, &resp, "actions.cancel response")
}
