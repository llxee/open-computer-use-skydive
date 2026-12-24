//go:build windows

package runtimecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

const rtMaxQueuedActions = 256

type rtStream struct {
	id                string
	state             string // open, finished, error, cancelled
	acceptedAppendSeq int64
	parsedCount       int64
	nextActionSeq     int64
	lineBuffer        *rtcore.LineBuffer
	acceptedDeltas    map[int64]string
	backpressureSeq   int64
	backpressureDelta string
	finalAppendSeq    int64
	finishResult      map[string]any
	stopReason        string
}

type rtQueuedAction struct {
	actionID     string
	streamID     string
	actionSeq    int64
	parsed       rtcore.ParsedAction
	stream       *rtStream
	arrivedQpcUs uint64
}

type rtProtectedTarget struct {
	ProcessName string `json:"processName"`
	WindowClass string `json:"windowClass"`
	WindowTitle string `json:"windowTitle"`
}

var builtinProtectedTargets = []rtProtectedTarget{
	{ProcessName: "1password"},
	{ProcessName: "bitwarden"},
	{ProcessName: "keepass"},
	{ProcessName: "keepassxc"},
	{ProcessName: "lastpass"},
	{ProcessName: "dashlane"},
	{ProcessName: "keeper"},
	{ProcessName: "roboform"},
	{ProcessName: "nordpass"},
	{ProcessName: "protonpass"},
	{ProcessName: "enpass"},
}

func protectedTargetsConfigPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return ""
	}
	return filepath.Join(base, "OpenComputerUse", "protected-targets.json")
}

func loadProtectedTargets() []rtProtectedTarget {
	targets := make([]rtProtectedTarget, len(builtinProtectedTargets))
	copy(targets, builtinProtectedTargets)
	path := protectedTargetsConfigPath()
	if path == "" {
		return targets
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return targets
	}
	var cfg struct {
		Targets []rtProtectedTarget `json:"targets"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return targets
	}
	for _, t := range cfg.Targets {
		if t.ProcessName == "" && t.WindowClass == "" && t.WindowTitle == "" {
			continue
		}
		targets = append(targets, t)
	}
	return targets
}

func protectedTargetMatches(t rtProtectedTarget, snap *rtSnapshot) bool {
	if t.ProcessName == "" && t.WindowClass == "" && t.WindowTitle == "" {
		return false
	}
	if t.ProcessName != "" {
		cur := strings.TrimSuffix(snap.processName, ".exe")
		want := strings.TrimSuffix(t.ProcessName, ".exe")
		if !strings.EqualFold(cur, want) {
			return false
		}
	}
	if t.WindowClass != "" && !strings.EqualFold(snap.windowClass, t.WindowClass) {
		return false
	}
	if t.WindowTitle != "" && snap.windowTitle != t.WindowTitle {
		return false
	}
	return true
}

func pressKeyNeedsConfirmation(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "shift+delete" || lower == "shift+del" {
		return true
	}
	if !strings.Contains(lower, "+") {
		return false
	}
	chord, perr := rtcore.ParseKeyChord(strings.TrimSpace(key))
	if perr != nil {
		// Defense in depth: a chord that is not understood must not bypass
		// protected-target confirmation; the schema parser rejects it later.
		return true
	}
	has := map[string]bool{}
	for _, modifier := range chord.Modifiers {
		has[modifier] = true
	}
	if has["win"] {
		// Windows-key chords reach system-level UI; confirm them explicitly.
		return true
	}
	switch chord.BaseKey {
	case "delete":
		if has["shift"] {
			return true
		}
	case "f4":
		if has["alt"] {
			return true
		}
	case "w", "z":
		if has["ctrl"] {
			return true
		}
	}
	return false
}

func (s *rtSession) protectedTargetConfirmLocked(snap *rtSnapshot, parsed rtcore.ParsedAction) bool {
	for _, t := range s.protectedTargets {
		if protectedTargetMatches(t, snap) {
			return true
		}
	}
	if parsed.Type == "press_key" {
		if key, ok := parsed.Params["key"].(string); ok {
			return pressKeyNeedsConfirmation(key)
		}
	}
	return false
}

func buildConsentDisplay(parsed rtcore.ParsedAction, snap *rtSnapshot, actionIndex int64, actionKind string, desktopHit *rtDesktopWindow) (string, map[string]any, string) {
	target := map[string]any{
		"app":         snap.processName,
		"windowTitle": snap.windowTitle,
	}
	elementText := ""
	if parsed.Target != nil {
		switch parsed.Target["kind"] {
		case "element":
			if v, ok := parsed.Target["elementIndex"].(int64); ok {
				elementText = fmt.Sprintf("element %d", v)
				if int(v) >= 0 && int(v) < len(snap.elements) {
					e := snap.elements[int(v)]
					target["element"] = map[string]any{
						"index":        int64(e.Index),
						"controlType":  e.ControlType,
						"automationId": e.AutomationID,
					}
				}
			}
		case "windowPoint":
			x, _ := parsed.Target["x"].(int64)
			y, _ := parsed.Target["y"].(int64)
			elementText = fmt.Sprintf("window point (%d,%d)", x, y)
		case "focused":
			elementText = "focused element"
			if desktopHit != nil {
				target["app"] = desktopHit.ProcessName
				target["windowTitle"] = desktopHit.WindowTitle
				target["windowClass"] = desktopHit.WindowClass
				target["windowId"] = desktopHit.WindowID
				target["pid"] = int64(desktopHit.PID)
				target["bounds"] = rectToMap(desktopHit.Bounds)
			}
		case "desktopPoint", "desktopElement":
			x, _ := parsed.Target["x"].(int64)
			y, _ := parsed.Target["y"].(int64)
			if parsed.Target["kind"] == "desktopElement" {
				idx, _ := parsed.Target["elementIndex"].(int64)
				elementText = fmt.Sprintf("desktop element %d", idx)
				if snap.desktop != nil {
					if el := findDesktopElement(snap.desktop.Elements, idx); el != nil {
						x = el.Frame.X + el.Frame.Width/2
						y = el.Frame.Y + el.Frame.Height/2
						target["element"] = map[string]any{
							"index":        int64(el.Index),
							"controlType":  el.ControlType,
							"automationId": el.AutomationID,
							"windowId":     el.WindowID,
						}
					}
				}
				elementText = fmt.Sprintf("%s (%d,%d)", elementText, x, y)
			} else {
				elementText = fmt.Sprintf("desktop point (%d,%d)", x, y)
			}
			if desktopHit != nil {
				target["app"] = desktopHit.ProcessName
				target["windowTitle"] = desktopHit.WindowTitle
				target["windowClass"] = desktopHit.WindowClass
				target["windowId"] = desktopHit.WindowID
				target["pid"] = int64(desktopHit.PID)
				target["point"] = map[string]any{"x": x, "y": y}
			}
		case "focus", "app":
			elementText = actionKind
		}
	}
	_ = actionKind
	_ = actionIndex
	var summary, impact string
	switch parsed.Type {
	case "click":
		button, _ := parsed.Params["button"].(string)
		count, _ := parsed.Params["clickCount"].(int64)
		method, _ := parsed.Params["method"].(string)
		speed, _ := parsed.Params["speedPxPerSec"].(int64)
		summary = fmt.Sprintf("Click %s (%s, %s, %dx)", elementText, method, button, count)
		if speed > 0 {
			target["speedPxPerSec"] = speed
			summary = fmt.Sprintf("Click %s (%s, %s, %dx, %dpx/s)", elementText, method, button, count, speed)
		}
		if desktopHit != nil {
			summary = fmt.Sprintf("Click %s on %s (%s, %s, %dx)", elementText, desktopHit.ProcessName, method, button, count)
			if speed > 0 {
				summary = fmt.Sprintf("Click %s on %s (%s, %s, %dx, %dpx/s)", elementText, desktopHit.ProcessName, method, button, count, speed)
			}
			impact = "Moves the system pointer and sends a real mouse click via SendInput; it may open or activate a window."
		} else {
			impact = "Sends a mouse click to the target window."
		}
	case "hover":
		durationMs, _ := parsed.Params["durationMs"].(int64)
		speed, _ := parsed.Params["speedPxPerSec"].(int64)
		target["durationMs"] = durationMs
		if speed > 0 {
			target["speedPxPerSec"] = speed
		}
		if desktopHit != nil {
			summary = fmt.Sprintf("Hover %s on %s (%dms)", elementText, desktopHit.ProcessName, durationMs)
			if speed > 0 {
				summary = fmt.Sprintf("Hover %s on %s (%dms, approach %dpx/s)", elementText, desktopHit.ProcessName, durationMs, speed)
			}
			impact = "Moves the system pointer via SendInput and holds it over the desktop point; no mouse button is pressed and no window is opened."
		} else {
			summary = fmt.Sprintf("Hover %s (%dms)", elementText, durationMs)
			if speed > 0 {
				summary = fmt.Sprintf("Hover %s (%dms, approach %dpx/s)", elementText, durationMs, speed)
			}
			impact = "Moves the system pointer over the desktop point."
		}
	case "move":
		speed, _ := parsed.Params["speedPxPerSec"].(int64)
		target["speedPxPerSec"] = speed
		if desktopHit != nil {
			summary = fmt.Sprintf("Move pointer to %s on %s (%dpx/s)", elementText, desktopHit.ProcessName, speed)
			impact = "Moves the system pointer via SendInput at a bounded speed; no mouse button is pressed and no window is opened."
		} else {
			summary = fmt.Sprintf("Move pointer to %s (%dpx/s)", elementText, speed)
			impact = "Moves the system pointer at a bounded speed."
		}
	case "drag":
		button, _ := parsed.Params["button"].(string)
		toX, _ := parsed.Params["toX"].(int64)
		toY, _ := parsed.Params["toY"].(int64)
		durationMs, _ := parsed.Params["durationMs"].(int64)
		speed, _ := parsed.Params["speedPxPerSec"].(int64)
		target["dragTo"] = map[string]any{"x": toX, "y": toY}
		if speed > 0 {
			target["speedPxPerSec"] = speed
		} else {
			target["durationMs"] = durationMs
		}
		if desktopHit != nil {
			summary = fmt.Sprintf("Drag %s to desktop point (%d,%d) on %s (%s, %dms)", elementText, toX, toY, desktopHit.ProcessName, button, durationMs)
			if speed > 0 {
				summary = fmt.Sprintf("Drag %s to desktop point (%d,%d) on %s (%s, %dpx/s)", elementText, toX, toY, desktopHit.ProcessName, button, speed)
			}
			impact = "Moves the system pointer via SendInput with the mouse button held; it may move windows, select content or drag items."
		} else {
			summary = fmt.Sprintf("Drag %s to desktop point (%d,%d) (%s, %dms)", elementText, toX, toY, button, durationMs)
			if speed > 0 {
				summary = fmt.Sprintf("Drag %s to desktop point (%d,%d) (%s, %dpx/s)", elementText, toX, toY, button, speed)
			}
			impact = "Moves the system pointer with the mouse button held."
		}
	case "type_text":
		text, _ := parsed.Params["text"].(string)
		summary = fmt.Sprintf("Type %d bytes into %s", len(text), elementText)
		impact = "Sends keyboard input to the focused element. Text content is not shown."
	case "press_key":
		key, _ := parsed.Params["key"].(string)
		summary = fmt.Sprintf("Press key %q on %s", key, elementText)
		impact = "Sends a key press to the target window."
	case "set_value":
		value, _ := parsed.Params["value"].(string)
		summary = fmt.Sprintf("Replace value of %s (%d bytes)", elementText, len(value))
		impact = "Replaces the element value. The previous value may be lost."
	case "scroll":
		direction, _ := parsed.Params["direction"].(string)
		pages, _ := parsed.Params["pages"].(int64)
		summary = fmt.Sprintf("Scroll %s by %d page(s) on %s", direction, pages, elementText)
		impact = "Scrolls the target element."
	default:
		summary = fmt.Sprintf("Perform %s on %s", parsed.Type, elementText)
		impact = "Sends input to the target window."
	}
	return summary, target, impact
}

func extractActionType(line string) string {
	var obj struct {
		Type any `json:"type"`
	}
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return "unknown"
	}
	if s, ok := obj.Type.(string); ok && s != "" && len(s) <= 64 {
		return s
	}
	return "unknown"
}

func actionTargetKind(line string) string {
	var obj struct {
		Target map[string]any `json:"target"`
	}
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		return ""
	}
	kind, _ := obj.Target["kind"].(string)
	return kind
}

func (s *rtSession) actionResultParamsLocked(job *rtQueuedAction, status, delivery string, resErr *rtError, extras map[string]any) map[string]any {
	out := map[string]any{
		"actionId":           job.actionID,
		"streamId":           job.streamID,
		"actionSeq":          job.actionSeq,
		"type":               job.parsed.Type,
		"status":             status,
		"delivery":           delivery,
		"releasedHeldInputs": []any{},
	}
	for key, value := range extras {
		switch key {
		case "actionId", "streamId", "actionSeq", "type", "status", "delivery", "releasedHeldInputs", "error":
			continue
		default:
			out[key] = value
		}
	}
	if resErr != nil {
		out["error"] = map[string]any{
			"ocuCode":   resErr.OcuCode,
			"retryable": resErr.Retryable,
			"message":   resErr.Message,
		}
	}
	if s.observationRevision > 0 {
		out["observationRevision"] = s.observationRevision
	}
	return out
}

func (s *rtSession) emitActionResultLocked(actionID, streamID string, actionSeq int64, actionType, status, delivery string, resErr *rtError) {
	if s.peer == nil {
		return
	}
	out := map[string]any{
		"actionId":           actionID,
		"streamId":           streamID,
		"actionSeq":          actionSeq,
		"type":               actionType,
		"status":             status,
		"delivery":           delivery,
		"releasedHeldInputs": []any{},
	}
	if resErr != nil {
		out["error"] = map[string]any{
			"ocuCode":   resErr.OcuCode,
			"retryable": resErr.Retryable,
			"message":   resErr.Message,
		}
	}
	if s.observationRevision > 0 {
		out["observationRevision"] = s.observationRevision
	}
	_ = s.peer.sendNotification("notifications/action.result", out)
}

func (s *rtSession) cancelQueuedLocked(streamIDs map[string]bool, all bool) []string {
	cancelled := make([]string, 0)
	if len(s.queue) > 0 {
		kept := make([]*rtQueuedAction, 0, len(s.queue))
		for _, job := range s.queue {
			if all || streamIDs[job.streamID] {
				s.emitActionResultLocked(job.actionID, job.streamID, job.actionSeq, job.parsed.Type, "cancelled", "not_started", nil)
				cancelled = append(cancelled, job.actionID)
				continue
			}
			kept = append(kept, job)
		}
		s.queue = kept
	}
	if all {
		for _, st := range s.streams {
			if st.state == "open" {
				st.state = "cancelled"
			}
		}
		s.activeStream = nil
	} else {
		for id := range streamIDs {
			if st := s.streams[id]; st != nil && st.state == "open" {
				st.state = "cancelled"
			}
		}
		if s.activeStream != nil && streamIDs[s.activeStream.id] {
			s.activeStream = nil
		}
	}
	return cancelled
}

func (s *rtSession) cancelQueuedForStreamLocked(streamID string) []string {
	return s.cancelQueuedLocked(map[string]bool{streamID: true}, false)
}

func (s *rtSession) handleActionsAppend(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"streamId":  {},
		"appendSeq": {},
		"delta":     {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	streamID, fe := requiredString(params, "streamId", "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	rawSeq, ok := params["appendSeq"]
	if !ok {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.appendSeq", "required"))
		return
	}
	appendSeq, fe := parseJSONInt(rawSeq, 0, rtcore.MaxSafeJSONInteger)
	if fe != nil {
		fe.field = "params.appendSeq"
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	delta, fe := requiredString(params, "delta", "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	if !rtcore.StreamIDValid(streamID) {
		s.sendError(peer, frame.ID, newReasonError("action/invalid_stream", "Invalid streamId", "invalid_stream_id"))
		return
	}

	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.execution == "paused" {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newReasonError("session/invalid_state", "Session is paused", "paused"))
		return
	}

	st := s.streams[streamID]
	created := false
	if st != nil && st.state != "open" {
		state := st.state
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Stream is not open", map[string]any{
			"streamId":    streamID,
			"streamState": state,
			"reason":      "stream_not_open",
		}))
		return
	}
	if st == nil {
		if s.activeStream != nil {
			activeID := s.activeStream.id
			s.mu.Unlock()
			s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Another stream is already open", map[string]any{
				"streamId":       streamID,
				"activeStreamId": activeID,
				"reason":         "another_stream_open",
			}))
			return
		}
		if appendSeq != 0 {
			s.mu.Unlock()
			s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Stream must start with appendSeq 0", map[string]any{
				"streamId": streamID,
				"reason":   "stream_not_open",
			}))
			return
		}
		st = &rtStream{
			id:                streamID,
			state:             "open",
			acceptedAppendSeq: -1,
			lineBuffer:        rtcore.NewLineBuffer(MaxControlMessageBytes),
			acceptedDeltas:    map[int64]string{},
			backpressureSeq:   -1,
		}
		s.streams[streamID] = st
		s.activeStream = st
		created = true
	}

	// Idempotent replay / conflict for already-accepted appendSeq values.
	if appendSeq <= st.acceptedAppendSeq {
		if st.acceptedDeltas[appendSeq] == delta {
			result := map[string]any{
				"acceptedAppendSeq": st.acceptedAppendSeq,
				"parsedCount":       st.parsedCount,
				"queueDepth":        len(s.queue),
			}
			s.mu.Unlock()
			s.sendResult(peer, frame.ID, result)
			return
		}
		st.state = "error"
		st.stopReason = "stream_conflict"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_conflict", "appendSeq was reused with different delta", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "stream_conflict",
		}))
		return
	}
	expected := st.acceptedAppendSeq + 1
	if appendSeq > expected {
		st.state = "error"
		st.stopReason = "stream_gap"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_gap", "appendSeq is out of order", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "stream_gap",
		}))
		return
	}
	if st.backpressureSeq >= 0 && appendSeq == st.backpressureSeq && delta != st.backpressureDelta {
		st.state = "error"
		st.stopReason = "stream_conflict"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_conflict", "appendSeq was reused with different delta", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "stream_conflict",
		}))
		return
	}
	if len(s.queue) >= rtMaxQueuedActions {
		st.backpressureSeq = appendSeq
		st.backpressureDelta = delta
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newRetryableDomainError("session/backpressure", "Action queue is full", map[string]any{
			"retrySameSeq": appendSeq,
			"streamId":     streamID,
		}))
		return
	}
	if !rtcore.ValidUTF8String(delta) {
		st.state = "error"
		st.stopReason = "invalid_utf8"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_utf8", "Action stream delta is not valid Unicode", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "invalid_utf8",
		}))
		return
	}
	lines, overflow, err := st.lineBuffer.Append(delta)
	if err != nil {
		st.state = "error"
		st.stopReason = "invalid_utf8"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_utf8", "Action stream delta is not valid Unicode", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "invalid_utf8",
		}))
		return
	}
	st.acceptedAppendSeq = appendSeq
	st.acceptedDeltas[appendSeq] = delta
	st.backpressureSeq = -1
	st.backpressureDelta = ""
	lineArrivedQpcUs := qpcNowUs()

	type pendingNotification struct {
		method string
		params map[string]any
	}
	notifications := make([]pendingNotification, 0)
	var responseErr *rtError
	if overflow {
		st.state = "error"
		st.stopReason = "line_too_large"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		responseErr = newDomainError("protocol/message_too_large", "Action line exceeds the control message limit", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "line_too_large",
		})
	}

	parsedAny := false
	if responseErr == nil {
		for _, line := range lines {
			seq := st.nextActionSeq
			st.nextActionSeq++
			st.parsedCount++
			actionID := streamID + ":" + itoa(seq)
			parsed, perr := rtcore.ParseActionObject([]byte(line))
			if perr != nil && s.specVersion == rtproto.SpecVersionV2 && s.nativeInput {
				focusedParsed, focusedErr := rtcore.ParseFocusedInputAction([]byte(line))
				if focusedErr == nil {
					parsed, perr = focusedParsed, nil
				} else if actionTargetKind(line) == "focused" {
					parsed, perr = focusedParsed, focusedErr
				}
			}
			if perr != nil {
				if perr.OcuCode == rtcore.OcuCodeGlobalInputDisabled {
					actionType := extractActionType(line)
					st.state = "error"
					st.stopReason = "global_input_disabled"
					st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
					if s.activeStream == st {
						s.activeStream = nil
					}
					notifications = append(notifications, pendingNotification{
						method: "notifications/action.result",
						params: map[string]any{
							"actionId":           actionID,
							"streamId":           streamID,
							"actionSeq":          seq,
							"type":               actionType,
							"status":             "denied",
							"delivery":           "not_started",
							"releasedHeldInputs": []any{},
							"error": map[string]any{
								"ocuCode":   "safety/global_input_disabled",
								"retryable": false,
								"message":   "Global input is disabled in realtime mode",
							},
						},
					})
					if s.observationRevision > 0 {
						if res, ok := notifications[len(notifications)-1].params["observationRevision"]; ok {
							_ = res
						}
						notifications[len(notifications)-1].params["observationRevision"] = s.observationRevision
					}
					parsedAny = true
					break
				}
				st.state = "error"
				st.stopReason = perr.Reason
				st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
				if s.activeStream == st {
					s.activeStream = nil
				}
				details := map[string]any{
					"streamId":    streamID,
					"streamState": "error",
					"actionId":    actionID,
					"actionSeq":   seq,
					"reason":      perr.Reason,
				}
				if perr.Field != "" {
					details["field"] = perr.Field
				}
				code := perr.OcuCode
				if code == "" {
					code = "protocol/invalid_params"
				}
				responseErr = newDomainError(code, "Invalid action line", details)
				break
			}
			job := &rtQueuedAction{
				actionID:     actionID,
				streamID:     streamID,
				actionSeq:    seq,
				parsed:       parsed,
				stream:       st,
				arrivedQpcUs: lineArrivedQpcUs,
			}
			s.queue = append(s.queue, job)
			if s.execution == "idle" {
				s.execution = "running"
			}
			notifications = append(notifications, pendingNotification{
				method: "notifications/action.accepted",
				params: map[string]any{
					"actionId":  actionID,
					"streamId":  streamID,
					"actionSeq": seq,
					"type":      parsed.Type,
				},
			})
			parsedAny = true
		}
	}

	queueDepth := len(s.queue)
	acceptedSeq := st.acceptedAppendSeq
	parsedCount := st.parsedCount
	changed := created || parsedAny || responseErr != nil || st.state != "open"
	if changed {
		s.bumpStateLocked()
	}
	s.mu.Unlock()

	for _, n := range notifications {
		if s.peer != nil {
			_ = s.peer.sendNotification(n.method, n.params)
		}
	}
	if responseErr != nil {
		s.sendError(peer, frame.ID, responseErr)
		return
	}
	result := map[string]any{
		"acceptedAppendSeq": acceptedSeq,
		"parsedCount":       parsedCount,
		"queueDepth":        queueDepth,
	}
	if parsedAny {
		s.signalWake()
	}
	s.sendResult(peer, frame.ID, result)
}

func (s *rtSession) handleActionsFinish(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"streamId":       {},
		"finalAppendSeq": {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	streamID, fe := requiredString(params, "streamId", "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	rawFinal, ok := params["finalAppendSeq"]
	if !ok {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.finalAppendSeq", "required"))
		return
	}
	finalAppendSeq, fe := parseJSONInt(rawFinal, 0, rtcore.MaxSafeJSONInteger)
	if fe != nil {
		fe.field = "params.finalAppendSeq"
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	if !rtcore.StreamIDValid(streamID) {
		s.sendError(peer, frame.ID, newReasonError("action/invalid_stream", "Invalid streamId", "invalid_stream_id"))
		return
	}

	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.execution == "paused" {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newReasonError("session/invalid_state", "Session is paused", "paused"))
		return
	}
	st := s.streams[streamID]
	if st == nil {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Unknown stream", map[string]any{
			"streamId": streamID,
			"reason":   "unknown_stream",
		}))
		return
	}
	switch st.state {
	case "finished":
		if st.finalAppendSeq == finalAppendSeq {
			result := cloneResultMap(st.finishResult)
			s.mu.Unlock()
			s.sendResult(peer, frame.ID, result)
			return
		}
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_conflict", "Stream was finished with a different finalAppendSeq", map[string]any{
			"streamId":    streamID,
			"streamState": "finished",
			"reason":      "final_append_seq_conflict",
		}))
		return
	case "error", "cancelled":
		state := st.state
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Stream is not open", map[string]any{
			"streamId":    streamID,
			"streamState": state,
			"reason":      "stream_not_open",
		}))
		return
	}
	if finalAppendSeq > st.acceptedAppendSeq {
		st.state = "error"
		st.stopReason = "stream_gap"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_gap", "finalAppendSeq is greater than acceptedAppendSeq", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "final_append_seq_gap",
		}))
		return
	}
	if finalAppendSeq < st.acceptedAppendSeq {
		st.state = "error"
		st.stopReason = "stream_conflict"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/stream_conflict", "finalAppendSeq is less than acceptedAppendSeq", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "final_append_seq_conflict",
		}))
		return
	}
	if st.lineBuffer.HasNonBlankRemainder() {
		st.state = "error"
		st.stopReason = "incomplete_line"
		st.lineBuffer = rtcore.NewLineBuffer(MaxControlMessageBytes)
		if s.activeStream == st {
			s.activeStream = nil
		}
		s.bumpStateLocked()
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newDomainError("action/invalid_stream", "Stream has an incomplete trailing line", map[string]any{
			"streamId":    streamID,
			"streamState": "error",
			"reason":      "incomplete_line",
		}))
		return
	}
	st.state = "finished"
	st.finalAppendSeq = finalAppendSeq
	if s.activeStream == st {
		s.activeStream = nil
	}
	result := map[string]any{
		"streamId":          streamID,
		"state":             "finished",
		"acceptedAppendSeq": st.acceptedAppendSeq,
		"finalAppendSeq":    finalAppendSeq,
		"parsedCount":       st.parsedCount,
		"queueDepth":        len(s.queue),
	}
	st.finishResult = cloneResultMap(result)
	s.bumpStateLocked()
	s.mu.Unlock()
	s.sendResult(peer, frame.ID, result)
}

func parseActionID(actionID string) (string, int64, bool) {
	idx := strings.LastIndexByte(actionID, ':')
	if idx <= 0 || idx == len(actionID)-1 {
		return "", 0, false
	}
	streamID := actionID[:idx]
	seqText := actionID[idx+1:]
	if !rtcore.StreamIDValid(streamID) {
		return "", 0, false
	}
	var seq int64
	for i := 0; i < len(seqText); i++ {
		c := seqText[i]
		if c < '0' || c > '9' {
			return "", 0, false
		}
		seq = seq*10 + int64(c-'0')
		if seq > rtcore.MaxSafeJSONInteger {
			return "", 0, false
		}
	}
	return streamID, seq, true
}

func (s *rtSession) handleActionsCancel(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"commandId": {},
		"streamId":  {},
		"actionId":  {},
		"reason":    {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	commandID, fe := parseCommandID(params)
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	var streamID *string
	if raw, ok := params["streamId"]; ok {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.streamId", "must_be_string"))
			return
		}
		streamID = &value
	}
	var actionID *string
	if raw, ok := params["actionId"]; ok {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.actionId", "must_be_string"))
			return
		}
		actionID = &value
	}
	var reason *string
	if raw, ok := params["reason"]; ok {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "must_be_string"))
			return
		}
		if utf8.RuneCountInString(value) > rtMaxReasonChars {
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.reason", "too_long"))
			return
		}
		normalized := normalizeReasonText(value)
		reason = &normalized
	}
	normalizedParams := map[string]any{}
	if streamID != nil {
		normalizedParams["streamId"] = *streamID
	}
	if actionID != nil {
		normalizedParams["actionId"] = *actionID
	}
	if reason != nil {
		normalizedParams["reason"] = *reason
	}
	digest, err := computeCommandDigest("actions.cancel", normalizedParams)
	if err != nil {
		s.sendError(peer, frame.ID, newInternalError("Internal error"))
		return
	}

	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.lookupCommandLocked(peer, frame.ID, "actions.cancel", commandID, digest) {
		s.mu.Unlock()
		return
	}
	if streamID != nil && !rtcore.StreamIDValid(*streamID) {
		rtErr := newReasonError("action/invalid_stream", "Invalid streamId", "invalid_stream_id")
		s.storeCommandErrorLocked("actions.cancel", commandID, digest, rtErr)
		s.mu.Unlock()
		s.sendError(peer, frame.ID, rtErr)
		return
	}
	all := streamID == nil && actionID == nil
	targetStreams := map[string]bool{}
	if streamID == nil && actionID != nil {
		sid, _, ok := parseActionID(*actionID)
		if !ok || s.streams[sid] == nil {
			rtErr := newProtocolInvalidParams("params.actionId", "unknown_action")
			s.storeCommandErrorLocked("actions.cancel", commandID, digest, rtErr)
			s.mu.Unlock()
			s.sendError(peer, frame.ID, rtErr)
			return
		}
		streamID = &sid
	}
	if streamID != nil {
		st := s.streams[*streamID]
		if st == nil {
			rtErr := newReasonError("action/invalid_stream", "Unknown stream", "unknown_stream")
			s.storeCommandErrorLocked("actions.cancel", commandID, digest, rtErr)
			s.mu.Unlock()
			s.sendError(peer, frame.ID, rtErr)
			return
		}
		if actionID != nil {
			sid, _, ok := parseActionID(*actionID)
			if !ok || sid != *streamID {
				rtErr := newReasonError("action/invalid_stream", "actionId does not belong to streamId", "action_not_in_stream")
				s.storeCommandErrorLocked("actions.cancel", commandID, digest, rtErr)
				s.mu.Unlock()
				s.sendError(peer, frame.ID, rtErr)
				return
			}
		}
		targetStreams[*streamID] = true
	}

	cancelledIDs := s.cancelQueuedLocked(targetStreams, all)
	inFlightID := ""
	if s.current != nil && (all || targetStreams[s.current.job.streamID]) {
		inFlightID = s.current.job.actionID
		if s.current.cancelKind == "" {
			s.current.cancelKind = "action_cancel"
		}
		s.current.cancel()
		if s.current.stage == "consent" && s.current.uiRequestID != "" {
			s.resolveUIRequestLocked(s.current.uiRequestID, "cancel_requested")
		}
	}
	if cancelledIDs == nil {
		cancelledIDs = []string{}
	}
	result := map[string]any{
		"cancelledActionIds": cancelledIDs,
		"releasedHeldInputs": []any{},
	}
	if inFlightID != "" {
		result["inFlightActionId"] = inFlightID
	}
	s.storeCommandResultLocked("actions.cancel", commandID, digest, result)
	s.bumpStateLocked()
	s.mu.Unlock()
	s.sendResult(peer, frame.ID, result)
}

func (s *rtSession) popNextJob() (*rtRunningAction, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.execution == "paused" || s.execution == "awaiting_consent" {
		return nil, false
	}
	if len(s.queue) == 0 {
		if s.execution == "running" {
			s.execution = "idle"
			s.bumpStateLocked()
		}
		return nil, false
	}
	job := s.queue[0]
	s.queue = s.queue[1:]
	ctx, cancel := context.WithCancel(context.Background())
	cur := &rtRunningAction{job: job, ctx: ctx, cancel: cancel, stage: "preflight"}
	s.current = cur
	if s.execution == "idle" {
		s.execution = "running"
	}
	s.bumpStateLocked()
	return cur, true
}

func (s *rtSession) schedulerLoop() {
	for {
		select {
		case <-s.done:
			return
		case <-s.wake:
		}
		for {
			select {
			case <-s.done:
				return
			default:
			}
			cur, ok := s.popNextJob()
			if !ok {
				break
			}
			s.executeJob(cur)
		}
	}
}

type rtCompleteOpts struct {
	cancelStream bool
	streamState  string
	pauseReason  string
	extras       map[string]any
}

func (s *rtSession) completeAction(cur *rtRunningAction, status, delivery string, resErr *rtError, opts rtCompleteOpts) {
	s.mu.Lock()
	if s.current == cur {
		s.current = nil
	}
	params := s.actionResultParamsLocked(cur.job, status, delivery, resErr, opts.extras)
	if s.peer != nil {
		_ = s.peer.sendNotification("notifications/action.result", params)
	}
	if opts.cancelStream {
		s.cancelQueuedForStreamLocked(cur.job.streamID)
		if st := s.streams[cur.job.streamID]; st != nil && st.state == "open" {
			if opts.streamState != "" {
				st.state = opts.streamState
			} else {
				st.state = "error"
			}
			if s.activeStream == st {
				s.activeStream = nil
			}
		}
	}
	if !s.ended {
		if opts.pauseReason != "" {
			s.execution = "paused"
			s.pauseReason = opts.pauseReason
			s.invalidateAllUIPendingLocked("invalidated", "invalidated")
		} else if s.execution == "awaiting_consent" {
			s.execution = "running"
		}
		if s.execution == "running" && len(s.queue) == 0 && s.current == nil {
			s.execution = "idle"
		}
		s.bumpStateLocked()
	}
	s.mu.Unlock()
}

func (s *rtSession) cancelKindFor(cur *rtRunningAction) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur == nil {
		return ""
	}
	return cur.cancelKind
}

func (s *rtSession) setCurrentStage(cur *rtRunningAction, stage string) {
	s.mu.Lock()
	cur.stage = stage
	s.mu.Unlock()
}

func (s *rtSession) actionCancelled(cur *rtRunningAction) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cur.cancelKind != "" || cur.ctx.Err() != nil
}

func (s *rtSession) snapshotIsLatest(snap *rtSnapshot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot != nil && s.snapshot == snap && !s.ended
}

func observedElementsEqual(a, b rtObservedElement) bool {
	if a.Index != b.Index || a.ControlType != b.ControlType || a.AutomationID != b.AutomationID || a.NameDigest != b.NameDigest || a.Frame != b.Frame {
		return false
	}
	if len(a.RuntimeID) != len(b.RuntimeID) {
		return false
	}
	for i := range a.RuntimeID {
		if a.RuntimeID[i] != b.RuntimeID[i] {
			return false
		}
	}
	if (a.WindowHandle == nil) != (b.WindowHandle == nil) {
		return false
	}
	if a.WindowHandle != nil && *a.WindowHandle != *b.WindowHandle {
		return false
	}
	return true
}

func validateTargetAgainstObserved(snap *rtSnapshot, target map[string]any, observed *rtObservedWindow) (rtcore.TargetIdentity, *rtError) {
	if observed.WindowID != snap.windowID || observed.PID != snap.pid || observed.WindowBounds != snap.windowBounds {
		return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Target window geometry or identity changed")
	}
	// Focus summary is advisory context, not target identity: opening the host's
	// native consent/confirm dialog moves focus away from the target window, and
	// focus changes must not make a still-validated confirmation stale. Target
	// identity is window id/pid/bounds plus element identity (per protocol §5.1).
	kind, _ := target["kind"].(string)
	switch kind {
	case "element":
		idx, _ := target["elementIndex"].(int64)
		if idx < 0 || idx >= int64(len(observed.Elements)) {
			return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Target element index is out of range")
		}
		cur := observed.Elements[int(idx)]
		var expected *rtObservedElement
		for i := range snap.elements {
			if snap.elements[i].Index == cur.Index {
				expected = &snap.elements[i]
				break
			}
		}
		if expected == nil || !observedElementsEqual(*expected, cur) {
			return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Target element identity changed")
		}
		identity := observedElementToIdentity(cur)
		return rtcore.TargetIdentity{
			Kind:         "element",
			WindowID:     observed.WindowID,
			PID:          observed.PID,
			WindowBounds: observed.WindowBounds,
			Element:      &identity,
		}, nil
	case "windowPoint":
		x, _ := target["x"].(int64)
		y, _ := target["y"].(int64)
		if x < 0 || y < 0 || x >= snap.windowBounds.Width || y >= snap.windowBounds.Height {
			return rtcore.TargetIdentity{}, newSimpleDomainError("action/stale_target", "Target window point is outside the observed window")
		}
		return rtcore.TargetIdentity{
			Kind:         "windowPoint",
			WindowID:     observed.WindowID,
			PID:          observed.PID,
			WindowBounds: observed.WindowBounds,
		}, nil
	default:
		return rtcore.TargetIdentity{}, newProtocolInvalidParams("target.kind", "unsupported_kind")
	}
}

// Index is a position in a UIA enumeration, not a durable control ID. For
// plain Enter only, resolve a unique, otherwise identical element after a
// reorder. Keep the original logical index for the consent digest; PowerShell
// locates the element by RuntimeId and verifies live focus before posting.
func validateWindowAction(snap *rtSnapshot, parsed rtcore.ParsedAction, observed *rtObservedWindow, v2 bool) (rtcore.TargetIdentity, bool, *rtError) {
	identity, err := validateTargetAgainstObserved(snap, parsed.Target, observed)
	if err == nil || !v2 || parsed.Type != "press_key" || parsed.Params["key"] != "enter" || parsed.Target["kind"] != "element" {
		return identity, false, err
	}
	idx, ok := parsed.Target["elementIndex"].(int64)
	if !ok || idx < 0 || idx >= int64(len(snap.elements)) {
		return identity, false, err
	}
	expected := snap.elements[idx]
	if expected.Index != int(idx) || len(expected.RuntimeID) == 0 || expected.NameDigest == "" || observed.WindowClass != snap.windowClass || observed.ProcessName != snap.processName {
		return identity, false, err
	}
	found := -1
	for i, el := range observed.Elements {
		if !sameDesktopRuntimeID(expected.RuntimeID, el.RuntimeID) {
			continue
		}
		if found >= 0 || el.Index != i {
			return identity, false, err
		}
		found = i
	}
	if found < 0 || found == int(idx) {
		return identity, false, err
	}
	// Reuse every existing identity/geometry check without changing either
	// observation, including when the original index is now out of range.
	current := observed.Elements[found]
	current.Index = expected.Index
	if !observedElementsEqual(expected, current) || observed.WindowID != snap.windowID || observed.PID != snap.pid || observed.WindowBounds != snap.windowBounds {
		return identity, false, err
	}
	el := observedElementToIdentity(current)
	return rtcore.TargetIdentity{Kind: "element", WindowID: observed.WindowID, PID: observed.PID, WindowBounds: observed.WindowBounds, Element: &el}, true, nil
}

// minimalWindowTargetIdentity builds an unvalidated identity when safety
// guards are disabled. Element targets reuse the snapshot element identity
// when present; otherwise only the window identity is carried.
func minimalWindowTargetIdentity(snap *rtSnapshot, target map[string]any) rtcore.TargetIdentity {
	kind, _ := target["kind"].(string)
	if kind == "element" && snap != nil {
		idx, _ := target["elementIndex"].(int64)
		for i := range snap.elements {
			if int64(snap.elements[i].Index) == idx {
				el := observedElementToIdentity(snap.elements[i])
				return rtcore.TargetIdentity{Kind: "element", WindowID: snap.windowID, PID: snap.pid, WindowBounds: snap.windowBounds, Element: &el}
			}
		}
	}
	if snap == nil {
		return rtcore.TargetIdentity{}
	}
	return rtcore.TargetIdentity{Kind: "windowPoint", WindowID: snap.windowID, PID: snap.pid, WindowBounds: snap.windowBounds}
}

func (s *rtSession) computeDigest(snap *rtSnapshot, job *rtQueuedAction, identity rtcore.TargetIdentity) (string, error) {
	var key []byte
	if s.server != nil {
		key = s.server.digestKey[:]
	} else {
		key = make([]byte, 32)
	}
	return rtcore.ComputeActionDigest(key, rtcore.ActionDigestInput{
		SessionID:           s.sessionID,
		Epoch:               s.epoch,
		SnapshotID:          snap.id,
		ObservationRevision: snap.observationRevision,
		GeometryRevision:    snap.geometryRevision,
		ActionSeq:           job.actionSeq,
		ActionID:            job.actionID,
		Type:                job.parsed.Type,
		NormalizedTarget:    job.parsed.Target,
		NormalizedParams:    job.parsed.Params,
		TargetIdentity:      identity,
	})
}

type psActionResponse struct {
	OK                bool   `json:"ok"`
	Phase             string `json:"phase"`
	Delivered         string `json:"delivered"`
	ForegroundChanged bool   `json:"foregroundChanged"`
	Error             string `json:"error"`
}

func dispatchRealtimeAction(ctx context.Context, snap *rtSnapshot, parsed rtcore.ParsedAction, v2 bool) (*psActionResponse, error) {
	return dispatchRealtimeActionWithSafety(ctx, snap, parsed, v2, false)
}

func dispatchRealtimeActionWithSafety(ctx context.Context, snap *rtSnapshot, parsed rtcore.ParsedAction, v2 bool, disableSafetyGuards bool) (*psActionResponse, error) {
	request := map[string]any{
		"tool":               "realtime_action",
		"window_id":          snap.windowID,
		"action_type":        parsed.Type,
		"skip_post_snapshot": true,
	}
	if disableSafetyGuards {
		request["disable_safety_guards"] = true
	}
	if parsed.Target != nil {
		switch parsed.Target["kind"] {
		case "element":
			idx, _ := parsed.Target["elementIndex"].(int64)
			var element *rtObservedElement
			for i := range snap.elements {
				if int64(snap.elements[i].Index) == idx {
					element = &snap.elements[i]
					break
				}
			}
			if element == nil {
				return nil, errors.New("element no longer exists in snapshot")
			}
			record := map[string]any{
				"index":        element.Index,
				"runtimeId":    append([]string(nil), element.RuntimeID...),
				"controlType":  element.ControlType,
				"automationId": element.AutomationID,
				"nameDigest":   element.NameDigest,
				"frame":        rectToMap(element.Frame),
			}
			if element.WindowHandle != nil {
				record["windowHandle"] = *element.WindowHandle
			}
			request["element"] = record
		case "windowPoint":
			x, _ := parsed.Target["x"].(int64)
			y, _ := parsed.Target["y"].(int64)
			request["window_point"] = map[string]any{"x": x, "y": y}
		}
	}
	switch parsed.Type {
	case "click":
		request["click_method"], _ = parsed.Params["method"].(string)
		request["mouse_button"], _ = parsed.Params["button"].(string)
		request["click_count"], _ = parsed.Params["clickCount"].(int64)
	case "type_text":
		request["text"], _ = parsed.Params["text"].(string)
	case "press_key":
		request["key"], _ = parsed.Params["key"].(string)
		if v2 && request["key"] == "enter" && !disableSafetyGuards {
			request["verify_focused_enter"] = true
		}
	case "set_value":
		request["value"], _ = parsed.Params["value"].(string)
	case "scroll":
		request["direction"], _ = parsed.Params["direction"].(string)
		request["pages"], _ = parsed.Params["pages"].(int64)
	}
	raw, err := runPSEngine(ctx, request)
	if err != nil {
		return nil, err
	}
	var resp psActionResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, errors.New("action backend returned invalid data")
	}
	return &resp, nil
}

func classifyPreflightError(errText string) (string, *rtError) {
	return classifyPreflightErrorWithSafety(errText, true)
}

func classifyPreflightErrorWithSafety(errText string, guardsEnabled bool) (string, *rtError) {
	lower := strings.ToLower(errText)
	if !guardsEnabled {
		if strings.Contains(lower, "not available") || strings.Contains(lower, "not found") {
			return "error", newSimpleDomainError("action/target_not_found", "Target window was not found")
		}
		if strings.Contains(lower, "password") {
			return "error", newSimpleDomainError("action/preflight_failed", "Target preflight failed")
		}
		return "error", newSimpleDomainError("action/stale_target", "Target changed before the action was dispatched")
	}
	switch {
	case strings.Contains(lower, "password"):
		return "denied", newSimpleDomainError("safety/protected_target", "Target is protected by the password field policy")
	case strings.Contains(lower, "not available") || strings.Contains(lower, "not found"):
		return "error", newSimpleDomainError("action/target_not_found", "Target window was not found")
	default:
		return "error", newSimpleDomainError("action/stale_target", "Target changed before the action was dispatched")
	}
}

// newActionBackendFailure keeps a bounded, redacted backend error detail so
// action_delivery_unknown failures can be diagnosed without exposing secrets.
func newActionBackendFailure(detail string) *rtError {
	message := "Action backend failed"
	if cleaned := sanitizeDiagnosticMessage(detail, 200); cleaned != "" {
		message += ": " + cleaned
	}
	return newInternalError(message)
}

func (s *rtSession) findSnapshotElement(snap *rtSnapshot, index int64) *rtObservedElement {
	for i := range snap.elements {
		if int64(snap.elements[i].Index) == index {
			return &snap.elements[i]
		}
	}
	return nil
}

func (s *rtSession) executeJob(cur *rtRunningAction) {
	job := cur.job
	parsed := job.parsed

	if parsed.Type == "wait" {
		s.executeWait(cur)
		return
	}

	// Snapshot lookup.
	started := time.Now()
	var preflight, dispatch time.Duration
	var reindexed bool
	v2 := s.specVersion == rtproto.SpecVersionV2
	if v2 && os.Getenv("OCU_DAILY_ACTION_TIMING") == "1" {
		defer func() {
			if preflight == 0 {
				preflight = time.Since(started)
			}
			fmt.Fprintf(os.Stderr, "action_timing seq=%d type=%s preflight_ms=%d dispatch_ms=%d total_ms=%d enter_reindexed=%t\n", job.actionSeq, parsed.Type, preflight.Milliseconds(), dispatch.Milliseconds(), time.Since(started).Milliseconds(), reindexed)
		}()
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	guardsEnabled := s.safetyGuardsEnabled()
	disableGuards := !guardsEnabled
	snap := s.snapshot
	if snap == nil {
		s.mu.Unlock()
		s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}
	if guardsEnabled {
		snapID, _ := parsed.Target["snapshotId"].(string)
		if snapID != snap.id {
			s.mu.Unlock()
			s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
	}
	s.mu.Unlock()

	if s.actionCancelled(cur) {
		s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
		return
	}

	targetKind, _ := parsed.Target["kind"].(string)
	isDesktopTarget := targetKind == "desktopPoint" || targetKind == "desktopElement"
	isFocusedTarget := targetKind == "focused"
	if isFocusedTarget && (s.specVersion != rtproto.SpecVersionV2 || !s.nativeInput) {
		s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/invalid_target", "Focused input is not enabled for this session"), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}
	if isFocusedTarget && parsed.Type != "press_key" && parsed.Type != "type_text" {
		s.completeAction(cur, "error", "not_started", newProtocolInvalidParams("type", "unsupported_type"), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}
	requiresDesktopSnapshot := isDesktopTarget || isFocusedTarget
	if guardsEnabled {
		if requiresDesktopSnapshot && snap.scope != "desktop" {
			message := "Desktop point requires a desktop observation snapshot"
			if isFocusedTarget {
				message = "Focused input requires a desktop observation snapshot"
			}
			s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/stale_target", message), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		if !requiresDesktopSnapshot && snap.scope == "desktop" {
			s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/stale_target", "Window target requires a window observation snapshot; desktop snapshots support only desktop targets"), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
	}

	// Pre-dispatch target validation against a fresh observation. UIA
	// observation time is excluded from the parse-to-dispatch metric.
	var excludedMetricUs uint64
	var identity rtcore.TargetIdentity
	var desktopPreflight *rtDesktopPreflight
	var desktopEndpointPreflight *rtDesktopPreflight
	var desktopX, desktopY, desktopOwner int64
	var desktopToX, desktopToY int64
	var focusedWindow rtDesktopWindow
	var focusedFocus []string
	var focusedValidated bool
	if isDesktopTarget {
		var fresh *rtDesktopObservation
		if guardsEnabled {
			if snap.desktop == nil || snap.desktop.VirtualScreen.Width <= 0 || snap.desktop.VirtualScreen.Height <= 0 {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/stale_target", "Desktop snapshot is unavailable"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			obsStartUs := qpcNowUs()
			var rtErr *rtError
			fresh, rtErr = fetchRealtimeDesktopObservation(cur.ctx, snap.maxElements, snap.textLimit)
			if obsEndUs := qpcNowUs(); obsEndUs > obsStartUs {
				excludedMetricUs += obsEndUs - obsStartUs
			}
			if s.actionCancelled(cur) {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				return
			}
			if rtErr != nil {
				s.completeAction(cur, "error", "not_started", rtErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
		}
		x, y, ownerWindowID, resolveErr := resolveDesktopClickPointWithSafety(snap, parsed.Target, fresh, disableGuards)
		if resolveErr != nil {
			s.completeAction(cur, "error", "not_started", resolveErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		desktopX, desktopY, desktopOwner = x, y, ownerWindowID
		if guardsEnabled {
			preflightStartUs := qpcNowUs()
			preflight, preErr := preflightDesktopClick(cur.ctx, x, y, &rtDesktopExpected{
				VirtualScreen:      snap.desktop.VirtualScreen,
				ForegroundWindowID: desktopObservationForegroundID(fresh),
			})
			if preEndUs := qpcNowUs(); preEndUs > preflightStartUs {
				excludedMetricUs += preEndUs - preflightStartUs
			}
			if s.actionCancelled(cur) {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				return
			}
			if preErr != nil {
				status := "error"
				if strings.HasPrefix(preErr.OcuCode, "safety/") {
					status = "denied"
				}
				s.completeAction(cur, status, "not_started", preErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			var targetErr *rtError
			identity, targetErr = validateDesktopTargetAgainstObserved(snap, parsed.Target, fresh, preflight, ownerWindowID, snap.maxElements, snap.textLimit)
			if targetErr != nil {
				s.completeAction(cur, "error", "not_started", targetErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			desktopPreflight = preflight
			if parsed.Type == "drag" {
				desktopToX, _ = parsed.Params["toX"].(int64)
				desktopToY, _ = parsed.Params["toY"].(int64)
				if desktopToX == x && desktopToY == y {
					s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/invalid_target", "Desktop drag destination must differ from the start point"), rtCompleteOpts{cancelStream: true, streamState: "error"})
					return
				}
				endStartUs := qpcNowUs()
				endPreflight, endErr := preflightDesktopClick(cur.ctx, desktopToX, desktopToY, &rtDesktopExpected{
					VirtualScreen:      snap.desktop.VirtualScreen,
					ForegroundWindowID: desktopObservationForegroundID(fresh),
				})
				if endEndUs := qpcNowUs(); endEndUs > endStartUs {
					excludedMetricUs += endEndUs - endStartUs
				}
				if s.actionCancelled(cur) {
					s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
					return
				}
				if endErr != nil {
					status := "error"
					if strings.HasPrefix(endErr.OcuCode, "safety/") {
						status = "denied"
					}
					s.completeAction(cur, status, "not_started", endErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
					return
				}
				if !s.snapshotIsLatest(snap) {
					s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
					return
				}
				if _, endTargetErr := validateDesktopEndpointAgainstObserved(snap, desktopToX, desktopToY, fresh, preflight, endPreflight); endTargetErr != nil {
					s.completeAction(cur, "error", "not_started", endTargetErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
					return
				}
				desktopEndpointPreflight = endPreflight
			}
		} else {
			identity = desktopMinimalTargetIdentity(snap, nil)
			if parsed.Type == "drag" {
				desktopToX, _ = parsed.Params["toX"].(int64)
				desktopToY, _ = parsed.Params["toY"].(int64)
				if desktopToX == x && desktopToY == y {
					s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/invalid_target", "Desktop drag destination must differ from the start point"), rtCompleteOpts{cancelStream: true, streamState: "error"})
					return
				}
			}
		}
	} else if isFocusedTarget {
		if guardsEnabled {
			if desktopMouseDisabledByEnv() {
				s.completeAction(cur, "denied", "not_started", focusedInputDisabledError(), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			obsStartUs := qpcNowUs()
			fresh, rtErr := fetchRealtimeDesktopObservation(cur.ctx, snap.maxElements, snap.textLimit)
			if obsEndUs := qpcNowUs(); obsEndUs > obsStartUs {
				excludedMetricUs += obsEndUs - obsStartUs
			}
			if s.actionCancelled(cur) {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				return
			}
			if rtErr != nil {
				status := "error"
				if strings.HasPrefix(rtErr.OcuCode, "safety/") {
					status = "denied"
				}
				s.completeAction(cur, status, "not_started", rtErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			fg, targetErr := validateFocusedInputTarget(snap, fresh)
			if targetErr != nil {
				s.completeAction(cur, "error", "not_started", targetErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			focus, focusErr := preflightFocusedInputWithSafety(cur.ctx, fg, parsed, false)
			if s.actionCancelled(cur) {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				return
			}
			if focusErr != nil {
				status := "error"
				if strings.HasPrefix(focusErr.OcuCode, "safety/") {
					status = "denied"
				}
				s.completeAction(cur, status, "not_started", focusErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !focusedRuntimeIDsEqual(snap.desktop.Focus, focus) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/stale_target", "Focused element changed; observe the desktop again"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			focusedWindow = fg
			focusedFocus = focus
			identity = focusedInputIdentity(fg, focus)
		} else {
			// Guards disabled: no fresh observation or PS preflight. The
			// dispatch call carries disable_safety_guards and performs the
			// actual key/text input directly.
			var fg rtDesktopWindow
			if snap.desktop != nil && snap.desktop.Foreground != nil {
				fg = *snap.desktop.Foreground
			}
			focusedWindow = fg
			focusedFocus = nil
			identity = focusedInputIdentity(fg, nil)
		}
	} else {
		if guardsEnabled {
			obsStartUs := qpcNowUs()
			observed, valErr := fetchRealtimeObservation(cur.ctx, snap.windowID, snap.maxElements, snap.textLimit)
			if obsEndUs := qpcNowUs(); obsEndUs > obsStartUs {
				excludedMetricUs += obsEndUs - obsStartUs
			}
			if s.actionCancelled(cur) {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				return
			}
			if valErr != nil {
				s.completeAction(cur, "error", "not_started", valErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			var targetErr *rtError
			identity, reindexed, targetErr = validateWindowAction(snap, parsed, observed, v2)
			if targetErr != nil {
				s.completeAction(cur, "error", "not_started", targetErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
		} else {
			identity = minimalWindowTargetIdentity(snap, parsed.Target)
		}
	}
	preflight = time.Since(started)
	actionDigest, err := s.computeDigest(snap, job, identity)
	if err != nil {
		s.completeAction(cur, "error", "not_started", newInternalError("Internal error"), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}

	// SafetyGate: protected target confirmation. The runtime-wide switch
	// bypasses confirmations entirely when disabled.
	s.mu.Lock()
	needConfirm := false
	if s.safetyGuardsEnabled() {
		if isDesktopTarget {
			needConfirm = s.protectedDesktopTargetConfirmLocked(desktopPreflight.Hit)
			if desktopEndpointPreflight != nil {
				needConfirm = needConfirm || s.protectedDesktopTargetConfirmLocked(desktopEndpointPreflight.Hit)
			}
		} else if isFocusedTarget {
			needConfirm = s.protectedDesktopTargetConfirmLocked(focusedWindow)
			if parsed.Type == "press_key" {
				key, ok := parsed.Params["key"].(string)
				needConfirm = needConfirm || !ok || pressKeyNeedsConfirmation(key)
			}
		} else {
			needConfirm = s.protectedTargetConfirmLocked(snap, parsed)
		}
	}
	uiAvailable := s.server != nil && s.server.hasUI()
	if s.ended {
		s.mu.Unlock()
		return
	}
	if needConfirm && !uiAvailable {
		s.mu.Unlock()
		s.completeAction(cur, "denied", "not_started", newSimpleDomainError("safety/consent_unavailable", "No native confirmation UI is available"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
		return
	}
	s.mu.Unlock()

	var challenge *rtConsentChallenge
	var uiReq *rtUIRequest
	var consentMetricStartUs uint64
	if needConfirm {
		consentMetricStartUs = qpcNowUs()
		// Pause native capture before the dialog is shown so dialog pixels can
		// never be captured into the video. The protocol media state stays
		// "streaming"; the helper restarts once the UI decision resolves.
		s.pauseCaptureForConfirm()

		s.mu.Lock()
		if s.ended {
			s.releaseConfirmCaptureLocked()
			s.mu.Unlock()
			return
		}
		if cur.cancelKind != "" || cur.ctx.Err() != nil {
			kind := cur.cancelKind
			s.releaseConfirmCaptureLocked()
			s.mu.Unlock()
			if kind == "action_cancel" || kind == "turn_end" {
				s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
			} else {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
			}
			return
		}
		consentID, err1 := randomHexID("cons_", 16)
		nonce, err2 := randomHexID("", 16)
		if err1 != nil || err2 != nil {
			s.releaseConfirmCaptureLocked()
			s.mu.Unlock()
			s.completeAction(cur, "error", "not_started", newInternalError("Internal error"), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		var desktopHit *rtDesktopWindow
		if isDesktopTarget && desktopPreflight != nil {
			hitCopy := desktopPreflight.Hit
			desktopHit = &hitCopy
		} else if isFocusedTarget {
			hitCopy := focusedWindow
			desktopHit = &hitCopy
		}
		summary, targetDisplay, impact := buildConsentDisplay(parsed, snap, job.actionSeq, parsed.Type, desktopHit)
		uiReq, err = s.newUIRequestLocked("confirm", rtConsentTTL)
		if err != nil {
			s.releaseConfirmCaptureLocked()
			s.mu.Unlock()
			s.completeAction(cur, "error", "not_started", newInternalError("Internal error"), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		challenge = &rtConsentChallenge{
			consentID:     consentID,
			nonce:         nonce,
			requestID:     uiReq.requestID,
			actionID:      job.actionID,
			actionSeq:     job.actionSeq,
			streamID:      job.streamID,
			actionDigest:  actionDigest,
			summary:       summary,
			target:        targetDisplay,
			impactPreview: impact,
			expiresAt:     uiReq.expiresAt,
		}
		uiReq.challenge = challenge
		cur.stage = "consent"
		cur.uiRequestID = uiReq.requestID
		s.execution = "awaiting_consent"
		s.bumpStateLocked()
		s.mu.Unlock()
	}

	if needConfirm {
		confirmParams := map[string]any{
			"requestId":     uiReq.requestID,
			"consentId":     challenge.consentID,
			"actionId":      challenge.actionID,
			"summary":       challenge.summary,
			"target":        challenge.target,
			"impactPreview": challenge.impactPreview,
			"expiresAt":     challenge.expiresAt.UTC().Format(time.RFC3339),
		}
		if s.server != nil {
			if sent := s.server.sendUIToUIs("ui.confirm", confirmParams); sent == 0 {
				s.resolveUIRequest(uiReq.requestID, "ui_unavailable")
			}
		}
		if s.peer != nil {
			_ = s.peer.sendNotification("notifications/consent.required", map[string]any{
				"sessionId":     s.sessionID,
				"epoch":         s.epoch,
				"consentId":     challenge.consentID,
				"actionId":      challenge.actionID,
				"summary":       challenge.summary,
				"target":        challenge.target,
				"impactPreview": challenge.impactPreview,
				"expiresAt":     challenge.expiresAt.UTC().Format(time.RFC3339),
			})
		}
		timer := time.NewTimer(time.Until(challenge.expiresAt))
		var outcome string
		select {
		case outcome = <-uiReq.decisionCh:
		case <-timer.C:
			s.resolveUIRequest(uiReq.requestID, "timeout")
			outcome = "timeout"
		case <-cur.ctx.Done():
			outcome = ""
		case <-s.done:
			outcome = ""
		}
		timer.Stop()
		if outcome == "" {
			// Ensure a request resolved only by context cancellation still
			// releases any capture pause and records its terminal outcome.
			s.resolveUIRequest(uiReq.requestID, "cancel_requested")
			kind := s.cancelKindFor(cur)
			if kind == "action_cancel" || kind == "turn_end" {
				s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
			} else {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
			}
			return
		}
		switch outcome {
		case "deny":
			s.completeAction(cur, "denied", "not_started", newSimpleDomainError("safety/consent_denied", "Confirmation was denied"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
			return
		case "cancel":
			s.completeAction(cur, "cancelled", "not_started", newSimpleDomainError("safety/consent_cancelled", "Confirmation was cancelled"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
			return
		case "timeout":
			s.completeAction(cur, "error", "not_started", newReasonError("safety/consent_stale", "Confirmation expired", "timeout"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
			return
		case "ui_unavailable":
			s.completeAction(cur, "error", "not_started", newSimpleDomainError("safety/consent_unavailable", "No native confirmation UI is available"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
			return
		case "cancel_requested", "turn_ended":
			s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
			return
		case "invalidated":
			kind := s.cancelKindFor(cur)
			if kind == "action_cancel" || kind == "turn_end" {
				s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
			} else {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
			}
			return
		case "allow":
			// Revalidate target and digest before dispatch.
			if s.actionCancelled(cur) {
				kind := s.cancelKindFor(cur)
				if kind == "action_cancel" || kind == "turn_end" {
					s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
				} else {
					s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
				}
				return
			}
			stale := false
			if isDesktopTarget {
				fresh2, rerr := fetchRealtimeDesktopObservation(cur.ctx, snap.maxElements, snap.textLimit)
				if s.actionCancelled(cur) {
					kind := s.cancelKindFor(cur)
					if kind == "action_cancel" || kind == "turn_end" {
						s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
					} else {
						s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
					}
					return
				}
				if rerr != nil || !s.snapshotIsLatest(snap) || desktopPreflight == nil || snap.desktop == nil {
					stale = true
				} else {
					x2, y2, owner2, rerr := resolveDesktopClickPoint(snap, parsed.Target, fresh2)
					if rerr != nil || x2 != desktopX || y2 != desktopY || owner2 != desktopOwner {
						stale = true
					} else {
						pre2, preErr := preflightDesktopClick(cur.ctx, x2, y2, &rtDesktopExpected{
							VirtualScreen:      snap.desktop.VirtualScreen,
							ForegroundWindowID: desktopObservationForegroundID(fresh2),
							Hit:                desktopPreflight.Hit,
						})
						if s.actionCancelled(cur) {
							kind := s.cancelKindFor(cur)
							if kind == "action_cancel" || kind == "turn_end" {
								s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
							} else {
								s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
							}
							return
						}
						if preErr != nil || !desktopWindowConsentIdentityEqual(pre2.Hit, desktopPreflight.Hit) ||
							pre2.VirtualScreen != desktopPreflight.VirtualScreen ||
							pre2.ForegroundWindowID != desktopPreflight.ForegroundWindowID {
							stale = true
						} else {
							identity2, targetErr := validateDesktopTargetAgainstObserved(snap, parsed.Target, fresh2, pre2, owner2, snap.maxElements, snap.textLimit)
							if targetErr != nil {
								stale = true
							} else if parsed.Type == "drag" {
								if desktopEndpointPreflight == nil {
									stale = true
								} else {
									endPre2, endErr := preflightDesktopClick(cur.ctx, desktopToX, desktopToY, &rtDesktopExpected{
										VirtualScreen:      snap.desktop.VirtualScreen,
										ForegroundWindowID: desktopObservationForegroundID(fresh2),
										Hit:                desktopEndpointPreflight.Hit,
									})
									if s.actionCancelled(cur) {
										kind := s.cancelKindFor(cur)
										if kind == "action_cancel" || kind == "turn_end" {
											s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
										} else {
											s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
										}
										return
									}
									if endErr != nil ||
										!desktopWindowConsentIdentityEqual(endPre2.Hit, desktopEndpointPreflight.Hit) ||
										endPre2.VirtualScreen != desktopEndpointPreflight.VirtualScreen ||
										endPre2.ForegroundWindowID != desktopEndpointPreflight.ForegroundWindowID {
										stale = true
									} else if _, endTargetErr := validateDesktopEndpointAgainstObserved(snap, desktopToX, desktopToY, fresh2, pre2, endPre2); endTargetErr != nil {
										stale = true
									} else {
										digest2, err := s.computeDigest(snap, job, identity2)
										if err != nil || digest2 != challenge.actionDigest || digest2 != actionDigest {
											stale = true
										} else {
											desktopPreflight = pre2
											desktopEndpointPreflight = endPre2
										}
									}
								}
							} else {
								digest2, err := s.computeDigest(snap, job, identity2)
								if err != nil || digest2 != challenge.actionDigest || digest2 != actionDigest {
									stale = true
								} else {
									desktopPreflight = pre2
								}
							}
						}
					}
				}
			} else if isFocusedTarget {
				if desktopMouseDisabledByEnv() {
					s.completeAction(cur, "denied", "not_started", focusedInputDisabledError(), rtCompleteOpts{cancelStream: true, streamState: "cancelled"})
					return
				}
				fresh2, rerr := fetchRealtimeDesktopObservation(cur.ctx, snap.maxElements, snap.textLimit)
				if s.actionCancelled(cur) {
					kind := s.cancelKindFor(cur)
					if kind == "action_cancel" || kind == "turn_end" {
						s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
					} else {
						s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
					}
					return
				}
				if rerr != nil || !s.snapshotIsLatest(snap) {
					stale = true
				} else if fg2, valErr := validateFocusedInputTarget(snap, fresh2); valErr != nil {
					stale = true
				} else if !desktopWindowConsentIdentityEqual(focusedWindow, fg2) {
					stale = true
				} else {
					focus2, focusErr := preflightFocusedInput(cur.ctx, fg2, parsed)
					if s.actionCancelled(cur) {
						kind := s.cancelKindFor(cur)
						if kind == "action_cancel" || kind == "turn_end" {
							s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
						} else {
							s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
						}
						return
					}
					if focusErr != nil || !focusedRuntimeIDsEqual(focusedFocus, focus2) || !focusedRuntimeIDsEqual(snap.desktop.Focus, focus2) {
						stale = true
					} else {
						identity2 := focusedInputIdentity(fg2, focus2)
						digest2, err := s.computeDigest(snap, job, identity2)
						if err != nil || digest2 != challenge.actionDigest || digest2 != actionDigest {
							stale = true
						} else {
							focusedWindow = fg2
							focusedFocus = focus2
							focusedValidated = true
						}
					}
				}
			} else {
				observed2, valErr := fetchRealtimeObservation(cur.ctx, snap.windowID, snap.maxElements, snap.textLimit)
				if s.actionCancelled(cur) {
					kind := s.cancelKindFor(cur)
					if kind == "action_cancel" || kind == "turn_end" {
						s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
					} else {
						s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
					}
					return
				}
				if valErr != nil || !s.snapshotIsLatest(snap) {
					stale = true
				} else {
					identity2, moved, targetErr := validateWindowAction(snap, parsed, observed2, v2)
					reindexed = reindexed || moved
					if targetErr != nil {
						stale = true
					} else {
						digest2, err := s.computeDigest(snap, job, identity2)
						if err != nil || digest2 != challenge.actionDigest || digest2 != actionDigest {
							stale = true
						}
					}
				}
			}
			if stale || challenge.consumed == false {
				// A consumed (resolved) challenge is expected here: the UI
				// decision consumes it, and this one-time execution path is
				// the single permitted use. Only stale context fails.
				if stale {
					s.completeAction(cur, "error", "not_started", newSimpleDomainError("safety/consent_stale", "Target context changed after confirmation"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
					return
				}
			}
			s.mu.Lock()
			if !s.ended {
				s.current = cur
				cur.stage = "preflight"
				cur.uiRequestID = ""
				s.execution = "running"
				s.bumpStateLocked()
			}
			s.mu.Unlock()
		}
	}

	if consentMetricStartUs > 0 {
		if consentEndUs := qpcNowUs(); consentEndUs > consentMetricStartUs {
			excludedMetricUs += consentEndUs - consentMetricStartUs
		}
	}

	if isFocusedTarget {
		// Consent-time revalidation is mandatory after an allow decision.
		// Without consent, the first preflight is already fresh and dispatch
		// performs the live PS focus verification, so avoid a redundant full
		// desktop observation + PS preflight round trip here.
		if needConfirm && !focusedValidated {
			s.completeAction(cur, "error", "not_started", newSimpleDomainError("safety/consent_stale", "Focused input consent target was not revalidated"), rtCompleteOpts{cancelStream: true, streamState: "cancelled", pauseReason: "consent_denied"})
			return
		}
		if s.safetyGuardsEnabled() {
			if !s.snapshotIsLatest(snap) {
				s.completeAction(cur, "error", "not_started", newSimpleDomainError("action/snapshot_expired", "Snapshot is expired"), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
			if desktopMouseDisabledByEnv() {
				s.completeAction(cur, "denied", "not_started", focusedInputDisabledError(), rtCompleteOpts{cancelStream: true, streamState: "error"})
				return
			}
		}
	}

	// Dispatch the action through the PowerShell backend.
	s.setCurrentStage(cur, "dispatch")
	if s.actionCancelled(cur) {
		s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
		return
	}
	if job.arrivedQpcUs > 0 {
		s.metrics.observeActionDispatch(job.arrivedQpcUs, qpcNowUs(), excludedMetricUs)
	}
	var resp *psActionResponse
	var desktopResp *psDesktopActionResponse
	var dispatchErr error
	dispatchStart := time.Now()
	dispatchGuardsEnabled := s.safetyGuardsEnabled()
	dispatchDisableGuards := !dispatchGuardsEnabled
	if isFocusedTarget {
		if dispatchGuardsEnabled && desktopMouseDisabledByEnv() {
			s.completeAction(cur, "denied", "not_started", focusedInputDisabledError(), rtCompleteOpts{cancelStream: true, streamState: "cancelled"})
			return
		}
		resp, dispatchErr = dispatchFocusedInputWithSafety(cur.ctx, focusedWindow, parsed, focusedFocus, dispatchDisableGuards)
	} else if isDesktopTarget {
		waitMs := int64(rtcore.DefaultDesktopWaitForWindowMs)
		if v, ok := parsed.Params["waitForWindowMs"].(int64); ok {
			waitMs = v
		}
		desktopResp, dispatchErr = dispatchRealtimeDesktopActionWithSafety(cur.ctx, snap, parsed, desktopPreflight, desktopEndpointPreflight, desktopX, desktopY, waitMs, dispatchDisableGuards)
	} else {
		resp, dispatchErr = dispatchRealtimeActionWithSafety(cur.ctx, snap, parsed, v2, dispatchDisableGuards)
	}
	dispatch = time.Since(dispatchStart)
	if dispatchErr != nil {
		if s.actionCancelled(cur) {
			s.completeAction(cur, "interrupted", "unknown", nil, rtCompleteOpts{})
			return
		}
		s.completeAction(cur, "error", "unknown", newActionBackendFailure(dispatchErr.Error()), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}
	if isDesktopTarget {
		if desktopResp.OK {
			extras := map[string]any{}
			if desktopResp.WindowDiscovery != nil {
				extras["windowDiscovery"] = desktopWindowDiscoveryMap(desktopResp.WindowDiscovery)
				if desktopResp.WindowDiscovery.WindowFound && desktopResp.WindowDiscovery.WindowID > 0 {
					s.mu.Lock()
					if !s.ended {
						s.boundWindowID = desktopResp.WindowDiscovery.WindowID
						s.bindingSource = "desktop_discovery"
					}
					s.mu.Unlock()
					extras["boundWindowId"] = desktopResp.WindowDiscovery.WindowID
				} else {
					s.mu.Lock()
					if !s.ended {
						s.boundWindowID = 0
						s.bindingSource = ""
					}
					s.mu.Unlock()
				}
			}
			s.completeAction(cur, "ok", "delivered", nil, rtCompleteOpts{extras: extras})
			return
		}
		if !s.actionCancelled(cur) && s.cancelKindFor(cur) == "" {
			if desktopResp.Phase == "preflight" {
				rtErr := mapDesktopPSError(desktopResp.ErrorCode, desktopResp.Error, "action/preflight_failed", "Desktop mouse preflight failed")
				status := "error"
				streamState := "error"
				if strings.HasPrefix(rtErr.OcuCode, "safety/") {
					status = "denied"
					streamState = "cancelled"
				}
				s.completeAction(cur, status, "not_started", rtErr, rtCompleteOpts{cancelStream: true, streamState: streamState})
				return
			}
			s.completeAction(cur, "error", "unknown", newActionBackendFailure(desktopResp.Error), rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		if desktopResp.Phase == "preflight" {
			s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
			return
		}
		s.completeAction(cur, "interrupted", "unknown", nil, rtCompleteOpts{})
		return
	}
	if resp.OK {
		if resp.ForegroundChanged {
			s.completeAction(cur, "ok", "delivered", nil, rtCompleteOpts{extras: map[string]any{
				"foregroundChanged": true,
				"limitations":       []string{"foreground_changed_after_chord_delivery"},
			}})
			return
		}
		s.completeAction(cur, "ok", "delivered", nil, rtCompleteOpts{})
		return
	}
	if !s.actionCancelled(cur) && s.cancelKindFor(cur) == "" {
		if resp.Phase == "preflight" {
			status, rtErr := classifyPreflightErrorWithSafety(resp.Error, dispatchGuardsEnabled)
			if isFocusedTarget {
				status, rtErr = classifyFocusedPreflightErrorWithSafety(resp.Error, dispatchGuardsEnabled)
			}
			s.completeAction(cur, status, "not_started", rtErr, rtCompleteOpts{cancelStream: true, streamState: "error"})
			return
		}
		s.completeAction(cur, "error", "unknown", newActionBackendFailure(resp.Error), rtCompleteOpts{cancelStream: true, streamState: "error"})
		return
	}
	// Cancellation arrived while the backend call was running.
	if resp.Phase == "preflight" && !resp.OK {
		s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
		return
	}
	if resp.OK {
		s.completeAction(cur, "ok", "delivered", nil, rtCompleteOpts{})
		return
	}
	s.completeAction(cur, "interrupted", "unknown", nil, rtCompleteOpts{})
}

func (s *rtSession) executeWait(cur *rtRunningAction) {
	job := cur.job
	durationMs, _ := job.parsed.Params["durationMs"].(int64)
	if durationMs < 0 {
		durationMs = 0
	}
	s.setCurrentStage(cur, "wait")
	if durationMs == 0 {
		s.mu.Lock()
		canceled := cur.cancelKind != ""
		kind := cur.cancelKind
		s.mu.Unlock()
		if canceled {
			if kind == "action_cancel" || kind == "turn_end" {
				s.completeAction(cur, "cancelled", "not_started", nil, rtCompleteOpts{})
			} else {
				s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
			}
			return
		}
		s.completeAction(cur, "ok", "not_started", nil, rtCompleteOpts{})
		return
	}
	timer := time.NewTimer(time.Duration(durationMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		s.completeAction(cur, "ok", "not_started", nil, rtCompleteOpts{})
	case <-cur.ctx.Done():
		s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
	case <-s.done:
		s.completeAction(cur, "interrupted", "not_started", nil, rtCompleteOpts{})
	}
}

// snapshotMaxElements/TextLimit accessors are stored on rtSnapshot below.
