package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/localstate"
)

// Additional RuntimeEventKind values for runtime notifications that have no
// direct agentbackend equivalent. The agent backend ignores unknown kinds, so
// these are safe to emit alongside the standard action_result events.
const (
	RuntimeEventSessionState    agentbackend.RuntimeEventKind = "session_state"
	RuntimeEventActionAccepted  agentbackend.RuntimeEventKind = "action_accepted"
	RuntimeEventConsentRequired agentbackend.RuntimeEventKind = "consent_required"
)

func normalizeNotificationMethod(method string) string {
	m := strings.TrimSpace(method)
	return strings.TrimPrefix(m, "notifications/")
}

// SubscribeEvents subscribes to runtime notifications and translates them into
// redacted agentbackend.RuntimeEvent values. The returned channel closes when
// ctx is done or the underlying notification stream closes.
func (a *AgentRuntimeAdapter) SubscribeEvents(ctx context.Context) (<-chan agentbackend.RuntimeEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	hub, err := a.ensureHub()
	if err != nil {
		return nil, err
	}
	subID, raw, ok := hub.subscribe()
	if !ok {
		return nil, closedf("notification stream is closed")
	}
	out := make(chan agentbackend.RuntimeEvent, 64)
	go func() {
		defer close(out)
		defer hub.unsubscribe(subID)
		for {
			select {
			case <-ctx.Done():
				return
			case n, ok := <-raw:
				if !ok {
					return
				}
				for _, ev := range a.translateNotification(n) {
					select {
					case out <- ev:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return out, nil
}

func (a *AgentRuntimeAdapter) translateNotification(n Notification) []agentbackend.RuntimeEvent {
	switch normalizeNotificationMethod(n.Method) {
	case "session.state":
		state, err := parseSessionState(n)
		if err != nil {
			return []agentbackend.RuntimeEvent{a.notificationErrorEvent(err)}
		}
		a.mu.Lock()
		stateCopy := state
		a.sessionState = &stateCopy
		a.mu.Unlock()
		return []agentbackend.RuntimeEvent{{
			Kind: RuntimeEventSessionState,
			At:   a.now(),
		}}
	case "action.accepted":
		runtimeID, err := parseActionAccepted(n)
		if err != nil {
			return []agentbackend.RuntimeEvent{a.notificationErrorEvent(err)}
		}
		return []agentbackend.RuntimeEvent{{
			Kind:     RuntimeEventActionAccepted,
			ActionID: a.mapRuntimeActionID(runtimeID),
			At:       a.now(),
		}}
	case "action.result":
		result, err := a.parseActionResultNotification(n)
		if err != nil {
			return []agentbackend.RuntimeEvent{a.notificationErrorEvent(err)}
		}
		return []agentbackend.RuntimeEvent{{
			Kind:     agentbackend.RuntimeEventActionResult,
			ActionID: result.ActionID,
			Result:   &result,
			At:       a.now(),
		}}
	case "consent.required":
		consent, err := a.parseConsentRequired(n)
		if err != nil {
			return []agentbackend.RuntimeEvent{a.notificationErrorEvent(err)}
		}
		return []agentbackend.RuntimeEvent{{
			Kind:      RuntimeEventConsentRequired,
			ActionID:  consent.ActionID,
			ConsentID: consent.ID,
			At:        a.now(),
		}}
	default:
		return nil
	}
}

func (a *AgentRuntimeAdapter) notificationErrorEvent(err error) agentbackend.RuntimeEvent {
	code := ErrorCode(err)
	if code == "" {
		code = CodeMalformedResponse
	}
	return agentbackend.RuntimeEvent{
		Kind:      agentbackend.RuntimeEventError,
		ErrorCode: code,
		At:        a.now(),
	}
}

func decodeNotificationParams(n Notification) (map[string]json.RawMessage, error) {
	raw := bytes.TrimSpace(n.Params)
	if len(raw) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	return decodeJSONObject(raw)
}

func boundedIdentifier(s string, maxBytes int) (string, bool) {
	if s == "" || len(s) > maxBytes {
		return "", false
	}
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", false
	}
	return s, true
}

func sanitizeNotificationText(s string, maxBytes int) string {
	return localstate.RedactText(s, maxBytes)
}

func parseSessionState(n Notification) (SessionState, error) {
	obj, err := decodeNotificationParams(n)
	if err != nil {
		return SessionState{}, err
	}
	var state SessionState
	if v, present, err := jsonString(obj, "sessionId"); err != nil {
		return SessionState{}, err
	} else if present {
		state.SessionID = sanitizeNotificationText(v, 128)
	}
	for _, field := range []struct {
		key  string
		dst  *int64
		name string
	}{
		{"epoch", &state.Epoch, "epoch"},
		{"sessionRevision", &state.SessionRevision, "sessionRevision"},
	} {
		v, present, err := jsonInt64(obj, field.key)
		if err != nil {
			return SessionState{}, err
		}
		if present {
			if v < 0 {
				return SessionState{}, malformedf("session.state %s must not be negative", field.name)
			}
			*field.dst = v
		}
	}
	for _, field := range []struct {
		key  string
		dst  *string
		max  int
		name string
	}{
		{"phase", &state.Phase, 64, "phase"},
		{"media", &state.Media, 64, "media"},
		{"execution", &state.Execution, 64, "execution"},
		{"control", &state.Control, 64, "control"},
		{"reason", &state.Reason, 128, "reason"},
	} {
		v, present, err := jsonString(obj, field.key)
		if err != nil {
			return SessionState{}, err
		}
		if present {
			*field.dst = sanitizeNotificationText(v, field.max)
		}
	}
	return state, nil
}

func parseActionAccepted(n Notification) (string, error) {
	obj, err := decodeNotificationParams(n)
	if err != nil {
		return "", err
	}
	rawID, present, err := jsonString(obj, "actionId")
	if err != nil {
		return "", err
	}
	if !present {
		return "", malformedf("action.accepted is missing actionId")
	}
	runtimeID, ok := boundedIdentifier(rawID, 256)
	if !ok {
		return "", malformedf("action.accepted actionId is invalid")
	}
	// Validate optional scalar fields' types; their values are not emitted.
	if _, _, err := jsonString(obj, "streamId"); err != nil {
		return "", err
	}
	if _, _, err := jsonInt64(obj, "actionSeq"); err != nil {
		return "", err
	}
	if _, _, err := jsonString(obj, "type"); err != nil {
		return "", err
	}
	return runtimeID, nil
}

func (a *AgentRuntimeAdapter) parseConsentRequired(n Notification) (*agentbackend.ConsentRequest, error) {
	obj, err := decodeNotificationParams(n)
	if err != nil {
		return nil, err
	}
	rawConsentID, present, err := jsonString(obj, "consentId")
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, malformedf("consent.required is missing consentId")
	}
	consentID, ok := boundedIdentifier(rawConsentID, 256)
	if !ok {
		return nil, malformedf("consent.required consentId is invalid")
	}
	rawActionID, present, err := jsonString(obj, "actionId")
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, malformedf("consent.required is missing actionId")
	}
	runtimeActionID, ok := boundedIdentifier(rawActionID, 256)
	if !ok {
		return nil, malformedf("consent.required actionId is invalid")
	}
	request := &agentbackend.ConsentRequest{
		ID:       consentID,
		ActionID: a.mapRuntimeActionID(runtimeActionID),
	}
	if risk, present, err := jsonString(obj, "risk"); err != nil {
		return nil, err
	} else if present {
		request.Risk = sanitizeNotificationText(risk, 64)
	}
	if expiresRaw, present, err := jsonString(obj, "expiresAt"); err != nil {
		return nil, err
	} else if present && expiresRaw != "" {
		parsed, perr := time.Parse(time.RFC3339Nano, expiresRaw)
		if perr != nil {
			return nil, malformedf("consent.required expiresAt must be RFC3339")
		}
		request.ExpiresAt = parsed
	}
	// summary, target and impactPreview are intentionally ignored: they are
	// display-only and may summarize sensitive action content.
	return request, nil
}

func (a *AgentRuntimeAdapter) parseActionResultNotification(n Notification) (agentbackend.ActionResult, error) {
	obj, err := decodeNotificationParams(n)
	if err != nil {
		return agentbackend.ActionResult{}, err
	}
	rawActionID, present, err := jsonString(obj, "actionId")
	if err != nil {
		return agentbackend.ActionResult{}, err
	}
	if !present {
		return agentbackend.ActionResult{}, malformedf("action.result is missing actionId")
	}
	runtimeID, ok := boundedIdentifier(rawActionID, 256)
	if !ok {
		return agentbackend.ActionResult{}, malformedf("action.result actionId is invalid")
	}
	rawStatus, present, err := jsonString(obj, "status")
	if err != nil {
		return agentbackend.ActionResult{}, err
	}
	if !present {
		return agentbackend.ActionResult{}, malformedf("action.result is missing status")
	}
	status, ok := mapRuntimeActionStatus(rawStatus)
	if !ok {
		return agentbackend.ActionResult{}, malformedf("action.result has an unsupported status")
	}
	mappedActionID, actionType, mapped := a.mappingForRuntime(runtimeID)
	if !mapped {
		mappedActionID = runtimeID
	}

	deliveryRaw, hasDelivery, err := jsonString(obj, "delivery")
	if err != nil {
		return agentbackend.ActionResult{}, err
	}
	var delivery agentbackend.DeliveryStatus
	if hasDelivery && deliveryRaw != "" {
		switch deliveryRaw {
		case "not_started":
			delivery = agentbackend.DeliveryNotStarted
		case "delivered":
			delivery = agentbackend.DeliveryDelivered
		case "partial":
			delivery = agentbackend.DeliveryPartial
		case "unknown":
			delivery = agentbackend.DeliveryUnknown
		default:
			return agentbackend.ActionResult{}, malformedf("action.result has an unsupported delivery")
		}
	} else {
		delivery = defaultDeliveryFor(status, actionType, rawStatus == "partial")
	}

	result := agentbackend.ActionResult{
		ActionID: mappedActionID,
		Status:   status,
		Delivery: delivery,
	}

	if rawErr, hasErr := obj["error"]; hasErr && !bytes.Equal(bytes.TrimSpace(rawErr), []byte("null")) {
		errObj, derr := decodeJSONObject(rawErr)
		if derr != nil {
			return agentbackend.ActionResult{}, malformedf("action.result error field must be an object")
		}
		if code, present, cerr := jsonString(errObj, "ocuCode"); cerr != nil {
			return agentbackend.ActionResult{}, cerr
		} else if present {
			result.ErrorCode = sanitizeNotificationText(code, 128)
		}
		if message, present, merr := jsonString(errObj, "message"); merr != nil {
			return agentbackend.ActionResult{}, merr
		} else if present {
			result.ErrorMessage = sanitizeNotificationText(message, 512)
		}
		if _, _, rerr := jsonBool(errObj, "retryable"); rerr != nil {
			return agentbackend.ActionResult{}, rerr
		}
	}
	if rawDiscovery, hasDiscovery := obj["windowDiscovery"]; hasDiscovery && !bytes.Equal(bytes.TrimSpace(rawDiscovery), []byte("null")) {
		discovery, derr := parseWindowDiscovery(rawDiscovery)
		if derr != nil {
			return agentbackend.ActionResult{}, derr
		}
		result.WindowDiscovery = discovery
	}
	if boundWindowID, present, berr := jsonInt64(obj, "boundWindowId"); berr != nil {
		return agentbackend.ActionResult{}, berr
	} else if present && boundWindowID > 0 {
		result.BoundWindowID = boundWindowID
	}
	return result, nil
}

func parseWindowDiscovery(raw json.RawMessage) (*agentbackend.WindowDiscovery, error) {
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return nil, err
	}
	discovery := &agentbackend.WindowDiscovery{}
	if status, present, serr := jsonString(obj, "status"); serr != nil {
		return nil, serr
	} else if present {
		switch status {
		case "window_found", "no_window_observed", "timed_out":
			discovery.Status = status
		default:
			discovery.Status = "unknown"
		}
	}
	if value, present, berr := jsonBool(obj, "windowFound"); berr != nil {
		return nil, berr
	} else if present {
		discovery.WindowFound = value
	}
	if value, present, berr := jsonBool(obj, "reused"); berr != nil {
		return nil, berr
	} else if present {
		discovery.Reused = value
	}
	if value, present, berr := jsonBool(obj, "newWindow"); berr != nil {
		return nil, berr
	} else if present {
		discovery.NewWindow = value
	}
	if value, present, berr := jsonBool(obj, "foregroundChanged"); berr != nil {
		return nil, berr
	} else if present {
		discovery.ForegroundChanged = value
	}
	if value, present, ierr := jsonInt64(obj, "waitedMs"); ierr != nil {
		return nil, ierr
	} else if present {
		if value < 0 {
			return nil, malformedf("windowDiscovery waitedMs must not be negative")
		}
		discovery.WaitedMs = value
	}
	if value, present, ierr := jsonInt64(obj, "windowId"); ierr != nil {
		return nil, ierr
	} else if present {
		if value < 0 {
			return nil, malformedf("windowDiscovery windowId must not be negative")
		}
		discovery.WindowID = value
	}
	return discovery, nil
}

func mapRuntimeActionStatus(raw string) (agentbackend.ActionStatus, bool) {
	switch raw {
	case "ok", "delivered":
		return agentbackend.ActionStatusDelivered, true
	case "error", "failed":
		return agentbackend.ActionStatusFailed, true
	case "denied":
		return agentbackend.ActionStatusDenied, true
	case "cancelled":
		return agentbackend.ActionStatusCancelled, true
	case "interrupted":
		return agentbackend.ActionStatusInterrupted, true
	case "timeout":
		return agentbackend.ActionStatusTimeout, true
	case "unknown":
		return agentbackend.ActionStatusUnknown, true
	case "partial":
		return agentbackend.ActionStatusUnknown, true
	default:
		return "", false
	}
}

func defaultDeliveryFor(status agentbackend.ActionStatus, actionType agentbackend.ActionType, partial bool) agentbackend.DeliveryStatus {
	if partial {
		return agentbackend.DeliveryPartial
	}
	switch status {
	case agentbackend.ActionStatusDelivered:
		if actionType == agentbackend.ActionWait {
			return agentbackend.DeliveryNotStarted
		}
		return agentbackend.DeliveryDelivered
	case agentbackend.ActionStatusFailed, agentbackend.ActionStatusInterrupted:
		if actionType == agentbackend.ActionWait {
			return agentbackend.DeliveryNotStarted
		}
		return agentbackend.DeliveryUnknown
	case agentbackend.ActionStatusUnknown:
		return agentbackend.DeliveryUnknown
	default:
		return agentbackend.DeliveryNotStarted
	}
}

func (a *AgentRuntimeAdapter) mapRuntimeActionID(runtimeID string) string {
	mapped, _, ok := a.mappingForRuntime(runtimeID)
	if !ok {
		return runtimeID
	}
	return mapped
}

func (a *AgentRuntimeAdapter) mappingForRuntime(runtimeID string) (agentID string, actionType agentbackend.ActionType, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	mapping := a.actionsByRuntime[runtimeID]
	if mapping == nil {
		return "", "", false
	}
	return mapping.agentID, mapping.actionType, true
}
