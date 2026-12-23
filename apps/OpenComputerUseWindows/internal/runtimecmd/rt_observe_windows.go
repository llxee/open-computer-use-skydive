//go:build windows

package runtimecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtcore"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

type rtObservedRect struct {
	X      int64 `json:"x"`
	Y      int64 `json:"y"`
	Width  int64 `json:"width"`
	Height int64 `json:"height"`
}

type rtObservedElementJSON struct {
	Index        int             `json:"index"`
	RuntimeID    []string        `json:"runtimeId"`
	ControlType  string          `json:"controlType"`
	AutomationID string          `json:"automationId"`
	NameDigest   string          `json:"nameDigest"`
	Name         string          `json:"name"`
	Value        string          `json:"value"`
	Actions      []string        `json:"actions,omitempty"`
	Frame        *rtObservedRect `json:"frame"`
	WindowHandle *int64          `json:"windowHandle"`
}

type rtObservedWindowJSON struct {
	WindowID       int64                   `json:"windowId"`
	PID            int                     `json:"pid"`
	WindowTitle    string                  `json:"windowTitle"`
	ProcessName    string                  `json:"processName"`
	WindowClass    string                  `json:"windowClass"`
	WindowBounds   *rtObservedRect         `json:"windowBounds"`
	Elements       []rtObservedElementJSON `json:"elements"`
	FocusedSummary string                  `json:"focusedSummary"`
	SelectedText   string                  `json:"selectedText"`
	TreeTruncated  bool                    `json:"treeTruncated"`
}

type psObserveResponse struct {
	OK          bool                  `json:"ok"`
	ErrorCode   string                `json:"errorCode"`
	Error       string                `json:"error"`
	Observation *rtObservedWindowJSON `json:"observation"`
}

type rtObservedElement struct {
	Index        int
	RuntimeID    []string
	ControlType  string
	AutomationID string
	NameDigest   string
	Name         string
	Value        string
	Actions      []string
	Frame        rtcore.Rect
	WindowHandle *int64
}

type rtObservedWindow struct {
	WindowID       int64
	PID            int
	WindowTitle    string
	ProcessName    string
	WindowClass    string
	WindowBounds   rtcore.Rect
	Elements       []rtObservedElement
	FocusedSummary string
	SelectedText   string
	TreeTruncated  bool
}

type rtSnapshot struct {
	id                  string
	sessionID           string
	epoch               int64
	observationRevision int64
	geometryRevision    int64
	maxElements         int64
	textLimit           int64
	scope               string // "window" (default/empty) or "desktop"
	windowID            int64
	pid                 int
	windowTitle         string
	processName         string
	windowClass         string
	windowBounds        rtcore.Rect
	elements            []rtObservedElement
	focusedSummary      string
	selectedText        string
	treeTruncated       bool
	desktop             *rtDesktopObservation
}

func (r *rtObservedRect) toRect() rtcore.Rect {
	if r == nil {
		return rtcore.Rect{}
	}
	return rtcore.Rect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
}

func rectToMap(r rtcore.Rect) map[string]any {
	return map[string]any{
		"x":      r.X,
		"y":      r.Y,
		"width":  r.Width,
		"height": r.Height,
	}
}

func observedElementToIdentity(e rtObservedElement) rtcore.ElementIdentity {
	runtimeID := make([]string, len(e.RuntimeID))
	copy(runtimeID, e.RuntimeID)
	var windowHandle *int64
	if e.WindowHandle != nil {
		v := *e.WindowHandle
		windowHandle = &v
	}
	return rtcore.ElementIdentity{
		Index:        e.Index,
		RuntimeID:    runtimeID,
		ControlType:  e.ControlType,
		AutomationID: e.AutomationID,
		NameDigest:   e.NameDigest,
		Frame:        e.Frame,
		WindowHandle: windowHandle,
	}
}

func fetchRealtimeObservation(ctx context.Context, windowID int64, maxElements, textLimit int64) (*rtObservedWindow, *rtError) {
	request := map[string]any{
		"tool":         "realtime_observe",
		"window_id":    windowID,
		"max_elements": maxElements,
		"text_limit":   textLimit,
	}
	raw, err := runPSEngine(ctx, request)
	if err != nil {
		if errors.Is(err, ErrPSEngineUnavailable) {
			return nil, newInternalError("Observation backend is unavailable")
		}
		return nil, newInternalError("Observation backend failed")
	}
	var resp psObserveResponse
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&resp); err != nil {
		return nil, newInternalError("Observation backend returned invalid data")
	}
	if !resp.OK || resp.Observation == nil {
		if resp.ErrorCode == "action/target_not_found" {
			return nil, newSimpleDomainError("action/target_not_found", "Target window was not found")
		}
		return nil, newSimpleDomainError("action/target_not_found", "Target window was not found")
	}
	obs := resp.Observation
	out := &rtObservedWindow{
		WindowID:       obs.WindowID,
		PID:            obs.PID,
		WindowTitle:    obs.WindowTitle,
		ProcessName:    obs.ProcessName,
		WindowClass:    obs.WindowClass,
		WindowBounds:   obs.WindowBounds.toRect(),
		FocusedSummary: obs.FocusedSummary,
		SelectedText:   obs.SelectedText,
		TreeTruncated:  obs.TreeTruncated,
		Elements:       make([]rtObservedElement, 0, len(obs.Elements)),
	}
	for _, e := range obs.Elements {
		runtimeID := make([]string, len(e.RuntimeID))
		copy(runtimeID, e.RuntimeID)
		var windowHandle *int64
		if e.WindowHandle != nil && *e.WindowHandle > 0 {
			v := *e.WindowHandle
			windowHandle = &v
		}
		out.Elements = append(out.Elements, rtObservedElement{
			Index:        e.Index,
			RuntimeID:    runtimeID,
			ControlType:  e.ControlType,
			AutomationID: e.AutomationID,
			NameDigest:   e.NameDigest,
			Name:         e.Name,
			Value:        e.Value,
			Actions:      append([]string(nil), e.Actions...),
			Frame:        e.Frame.toRect(),
			WindowHandle: windowHandle,
		})
	}
	return out, nil
}

func snapshotElementResponse(e rtObservedElement) map[string]any {
	runtimeID := e.RuntimeID
	if runtimeID == nil {
		runtimeID = []string{}
	}
	out := map[string]any{
		"index":        int64(e.Index),
		"runtimeId":    runtimeID,
		"controlType":  e.ControlType,
		"automationId": e.AutomationID,
		"nameDigest":   e.NameDigest,
		"frame":        rectToMap(e.Frame),
	}
	if e.WindowHandle != nil {
		out["windowHandle"] = *e.WindowHandle
	}
	return out
}

func (s *rtSession) handleObserve(peer rtPeer, frame WireFrame) {
	params, fe := decodeClosedParams(frame.Params, map[string]struct{}{
		"windowId":    {},
		"maxElements": {},
		"textLimit":   {},
		"scope":       {},
	}, "params")
	if fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	}
	windowID := int64(0)
	if value, fe := decodeOptionalInt(params, "windowId", "params", 0, rtcore.MaxSafeJSONInteger); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	} else if value != nil {
		windowID = *value
	}
	maxElements := int64(200)
	if value, fe := decodeOptionalInt(params, "maxElements", "params", 1, 1000); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	} else if value != nil {
		maxElements = *value
	}
	textLimit := int64(500)
	if value, fe := decodeOptionalInt(params, "textLimit", "params", 1, 10000); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	} else if value != nil {
		textLimit = *value
	}
	scope := ""
	scopeRequested := false
	if value, fe := decodeOptionalString(params, "scope", "params"); fe != nil {
		s.sendError(peer, frame.ID, newFieldError(fe))
		return
	} else if value != nil {
		scopeRequested = true
		switch *value {
		case "window", "desktop", "auto":
			scope = *value
		default:
			s.sendError(peer, frame.ID, newProtocolInvalidParams("params.scope", "unsupported_value"))
			return
		}
	}

	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("session/ended", "Session has ended"))
		return
	}
	if s.nativeInput {
		s.mu.Unlock()
		s.sendError(peer, frame.ID, newSimpleDomainError("protocol/unsupported_method", "Observe is unavailable in native input mode"))
		return
	}
	sessionID := s.sessionID
	epoch := s.epoch
	specVersion := s.specVersion
	s.mu.Unlock()

	if scopeRequested && specVersion != rtproto.SpecVersionV2 {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.scope", "unsupported_version"))
		return
	}
	if scope == "" {
		scope = "window"
	}
	if scope == "desktop" && windowID != 0 {
		s.sendError(peer, frame.ID, newProtocolInvalidParams("params.windowId", "not_allowed_with_desktop_scope"))
		return
	}

	frameCopy := frame
	frameCopy.ID = append(json.RawMessage(nil), frame.ID...)
	frameCopy.Params = nil
	key := requestIDKey(frameCopy.ID)
	ctx, done := s.beginRequest(key)
	go s.runObserve(peer, rtObserveRequest{
		frame:       frameCopy,
		sessionID:   sessionID,
		epoch:       epoch,
		specVersion: specVersion,
		windowID:    windowID,
		maxElements: maxElements,
		textLimit:   textLimit,
		scope:       scope,
	}, key, ctx, done)
}

type rtObserveRequest struct {
	frame       WireFrame
	sessionID   string
	epoch       int64
	specVersion string
	windowID    int64
	maxElements int64
	textLimit   int64
	scope       string
}

func (s *rtSession) observeCancelled(ctx context.Context, key string) bool {
	if ctx.Err() != nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended || s.cancelledRequestKeys[key]
}

func (s *rtSession) runObserve(peer rtPeer, req rtObserveRequest, key string, ctx context.Context, done func()) {
	defer done()
	s.observeMu.Lock()
	defer s.observeMu.Unlock()

	s.mu.Lock()
	if s.ended || s.cancelledRequestKeys[key] || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	boundWindowID := s.boundWindowID
	boundBindingSource := s.bindingSource
	s.mu.Unlock()

	frame := req.frame
	sessionID := req.sessionID
	epoch := req.epoch
	specVersion := req.specVersion
	windowID := req.windowID
	maxElements := req.maxElements
	textLimit := req.textLimit
	scope := req.scope

	var observed *rtObservedWindow
	var desktopObs *rtDesktopObservation
	var desktopTargets []rtDesktopElement
	resolvedAutoWindow := false
	staleBoundFallback := false
	boundResult := int64(0)
	bindingSourceResult := ""

	switch scope {
	case "window":
		var rtErr *rtError
		observed, rtErr = fetchRealtimeObservation(ctx, windowID, maxElements, textLimit)
		if s.observeCancelled(ctx, key) {
			return
		}
		if rtErr != nil {
			if s.observeCancelled(ctx, key) {
				return
			}
			s.sendError(peer, frame.ID, rtErr)
			return
		}
	case "desktop":
		var rtErr *rtError
		// An internal zero budget skips optional shell UIA discovery both
		// here and on subsequent preflight against this snapshot.
		if s.nativeInput {
			maxElements = 0
		}
		desktopObs, rtErr = fetchRealtimeDesktopObservation(ctx, maxElements, textLimit)
		if s.observeCancelled(ctx, key) {
			return
		}
		if rtErr != nil {
			if s.observeCancelled(ctx, key) {
				return
			}
			s.sendError(peer, frame.ID, rtErr)
			return
		}
	case "auto":
		if boundWindowID > 0 {
			var rtErr *rtError
			if s.observeCancelled(ctx, key) {
				return
			}
			observed, rtErr = fetchRealtimeObservation(ctx, boundWindowID, maxElements, textLimit)
			if s.observeCancelled(ctx, key) {
				return
			}
			if rtErr == nil {
				resolvedAutoWindow = true
				boundResult = boundWindowID
				bindingSourceResult = boundBindingSource
				if bindingSourceResult == "" {
					bindingSourceResult = "explicit"
				}
			} else {
				staleBoundFallback = true
				observed = nil
			}
		}
		if observed == nil {
			var rtErr *rtError
			if s.observeCancelled(ctx, key) {
				return
			}
			desktopObs, rtErr = fetchRealtimeDesktopObservation(ctx, maxElements, textLimit)
			if s.observeCancelled(ctx, key) {
				return
			}
			if rtErr != nil {
				if s.observeCancelled(ctx, key) {
					return
				}
				s.sendError(peer, frame.ID, rtErr)
				return
			}
			// A bound window that disappeared can be rebound to the newly
			// activated normal top-level window. Without an existing binding
			// the auto scope returns the desktop snapshot so the model can
			// inspect taskbar/desktop/Start before choosing a target.
			if staleBoundFallback && desktopObs != nil && desktopObs.Foreground != nil && desktopObs.Foreground.ShellRole == "window" {
				candidateID := desktopObs.Foreground.WindowID
				if s.observeCancelled(ctx, key) {
					return
				}
				wObs, wErr := fetchRealtimeObservation(ctx, candidateID, maxElements, textLimit)
				if s.observeCancelled(ctx, key) {
					return
				}
				if wErr == nil {
					observed = wObs
					desktopObs = nil
					resolvedAutoWindow = true
					boundResult = candidateID
					bindingSourceResult = "desktop_discovery"
				}
			}
		}
	}
	if s.observeCancelled(ctx, key) {
		return
	}

	if observed != nil {
		s.mu.Lock()
		if s.ended || ctx.Err() != nil || s.cancelledRequestKeys[key] {
			s.mu.Unlock()
			return
		}
		s.nextSnapshotSeq++
		snapID := "snap_" + itoa(s.nextSnapshotSeq)
		s.observationRevision++
		if !s.hasPrevBounds || s.prevScope != "window" || s.prevWindowID != observed.WindowID || s.prevBounds != observed.WindowBounds {
			s.geometryRevision++
			s.prevWindowID = observed.WindowID
			s.prevBounds = observed.WindowBounds
			s.hasPrevBounds = true
		}
		s.prevScope = "window"
		if resolvedAutoWindow {
			s.boundWindowID = boundResult
			if bindingSourceResult != "" {
				s.bindingSource = bindingSourceResult
			}
		}
		snapshot := &rtSnapshot{
			id:                  snapID,
			sessionID:           sessionID,
			epoch:               epoch,
			observationRevision: s.observationRevision,
			geometryRevision:    s.geometryRevision,
			maxElements:         maxElements,
			textLimit:           textLimit,
			scope:               "window",
			windowID:            observed.WindowID,
			pid:                 observed.PID,
			windowTitle:         observed.WindowTitle,
			processName:         observed.ProcessName,
			windowClass:         observed.WindowClass,
			windowBounds:        observed.WindowBounds,
			elements:            observed.Elements,
			focusedSummary:      observed.FocusedSummary,
			selectedText:        observed.SelectedText,
			treeTruncated:       observed.TreeTruncated,
		}
		s.snapshot = snapshot
		obsRevision := s.observationRevision
		geometryRevision := s.geometryRevision
		boundNow := s.boundWindowID
		bindingSourceNow := s.bindingSource
		s.mu.Unlock()

		elementList := make([]map[string]any, 0, len(observed.Elements))
		for _, e := range observed.Elements {
			elementList = append(elementList, snapshotElementResponse(e))
		}
		result := map[string]any{
			"snapshotId":          snapID,
			"observationRevision": obsRevision,
			"geometryRevision":    geometryRevision,
			"sessionId":           sessionID,
			"epoch":               epoch,
			"windowId":            observed.WindowID,
			"pid":                 int64(observed.PID),
			"windowBounds":        rectToMap(observed.WindowBounds),
			"elements":            elementList,
			"focusedSummary":      observed.FocusedSummary,
			"selectedText":        observed.SelectedText,
		}
		if observed.TreeTruncated {
			result["treeTruncated"] = true
		}
		if specVersion == rtproto.SpecVersionV2 && scope == "auto" {
			result["scope"] = "window"
			if boundNow > 0 {
				result["binding"] = map[string]any{
					"windowId": boundNow,
					"source":   bindingSourceNow,
				}
			}
		}
		if specVersion == rtproto.SpecVersionV2 {
			result = buildV02ObserveResult(frame, result, observed.Elements)
		}
		s.sendResult(peer, frame.ID, result)
		return
	}

	if desktopObs == nil {
		if s.observeCancelled(ctx, key) {
			return
		}
		s.sendError(peer, frame.ID, newInternalError("Observation backend returned invalid data"))
		return
	}
	desktopTargets = desktopObs.Elements

	s.mu.Lock()
	if s.ended || ctx.Err() != nil || s.cancelledRequestKeys[key] {
		s.mu.Unlock()
		return
	}
	s.nextSnapshotSeq++
	snapID := "snap_" + itoa(s.nextSnapshotSeq)
	s.observationRevision++
	fgID := int64(0)
	fgBounds := rtcore.Rect{}
	var fgPID int
	var fgTitle, fgProcess, fgClass string
	if desktopObs.Foreground != nil {
		fgID = desktopObs.Foreground.WindowID
		fgPID = desktopObs.Foreground.PID
		fgTitle = desktopObs.Foreground.WindowTitle
		fgProcess = desktopObs.Foreground.ProcessName
		fgClass = desktopObs.Foreground.WindowClass
		fgBounds = desktopObs.Foreground.Bounds
	}
	if !s.hasPrevDesktop || s.prevScope != "desktop" || s.prevDesktopBounds != desktopObs.VirtualScreen ||
		s.prevWindowID != fgID || s.prevBounds != fgBounds {
		s.geometryRevision++
		s.prevDesktopBounds = desktopObs.VirtualScreen
		s.prevWindowID = fgID
		s.prevBounds = fgBounds
		s.hasPrevDesktop = true
	}
	s.prevScope = "desktop"
	if scope == "auto" {
		// No valid window binding remains (initial desktop view or the bound
		// window closed). Report the cleared binding truthfully.
		s.boundWindowID = 0
		s.bindingSource = ""
	}
	snapshot := &rtSnapshot{
		id:                  snapID,
		sessionID:           sessionID,
		epoch:               epoch,
		observationRevision: s.observationRevision,
		geometryRevision:    s.geometryRevision,
		maxElements:         maxElements,
		textLimit:           textLimit,
		scope:               "desktop",
		windowID:            fgID,
		pid:                 fgPID,
		windowTitle:         fgTitle,
		processName:         fgProcess,
		windowClass:         fgClass,
		windowBounds:        fgBounds,
		desktop:             desktopObs,
	}
	s.snapshot = snapshot
	obsRevision := s.observationRevision
	geometryRevision := s.geometryRevision
	boundNow := s.boundWindowID
	bindingSourceNow := s.bindingSource
	s.mu.Unlock()

	result := desktopObservationResult(desktopObs, maxElements)
	result["snapshotId"] = snapID
	result["observationRevision"] = obsRevision
	result["geometryRevision"] = geometryRevision
	result["sessionId"] = sessionID
	result["epoch"] = epoch
	result["windowId"] = fgID
	if desktopObs.Foreground != nil {
		result["pid"] = int64(desktopObs.Foreground.PID)
		result["windowTitle"] = desktopObs.Foreground.WindowTitle
		result["processName"] = desktopObs.Foreground.ProcessName
		result["windowClass"] = desktopObs.Foreground.WindowClass
		result["windowBounds"] = rectToMap(desktopObs.Foreground.Bounds)
	} else {
		result["windowBounds"] = rectToMap(desktopObs.VirtualScreen)
	}
	if boundNow > 0 {
		result["binding"] = map[string]any{"windowId": boundNow, "source": bindingSourceNow}
	}
	if specVersion == rtproto.SpecVersionV2 {
		result = buildV02DesktopObserveResult(frame, result, desktopTargets)
	} else {
		// Desktop scope is only reachable under v0.2; keep a bounded shape if
		// a future caller reaches this branch.
		delete(result, "text")
	}
	s.sendResult(peer, frame.ID, result)
}

// buildV02DesktopObserveResult adds the bounded v0.2 desktop text rendering
// and deterministically trims elements/windows until the result fits the
// 64KiB control-message budget. v0.1 never receives desktop scope.
func buildV02DesktopObserveResult(frame WireFrame, result map[string]any, elements []rtDesktopElement) map[string]any {
	trimmed := false
	windows, _ := result["windows"].([]map[string]any)
	windowsLimit := len(windows)
	elementLimit := len(elements)
	for {
		elems := elements
		if elementLimit < len(elems) {
			elems = elems[:elementLimit]
			trimmed = true
		}
		elementMaps := make([]map[string]any, 0, len(elems))
		for _, el := range elems {
			elementMaps = append(elementMaps, desktopElementToMap(el))
		}
		result["elements"] = elementMaps
		if windowsLimit < len(windows) {
			result["windows"] = windows[:windowsLimit]
			trimmed = true
		}
		text := buildDesktopObservationText(elems)
		textTruncated := false
		if len(text) > rtproto.MaxObservationTextBytes {
			text = truncateUTF8Text(text, rtproto.MaxObservationTextBytes)
			textTruncated = true
		}
		if text != "" {
			result["text"] = text
		} else {
			delete(result, "text")
		}
		if textTruncated {
			result["textTruncated"] = true
		} else {
			delete(result, "textTruncated")
		}
		if trimmed {
			result["truncated"] = true
		}
		if _, err := encodeWireResponse(WireResponse{ID: frame.ID, Result: result}, MaxControlMessageBytes); err == nil {
			return result
		}
		if elementLimit > 0 {
			next := elementLimit - 8
			if next < 0 {
				next = 0
			}
			if next >= elementLimit {
				next = elementLimit / 2
			}
			elementLimit = next
			continue
		}
		if windowsLimit > 1 {
			next := windowsLimit / 2
			if next < 1 {
				next = 1
			}
			windowsLimit = next
			continue
		}
		if _, exists := result["text"]; exists {
			delete(result, "text")
			delete(result, "textTruncated")
			continue
		}
		if _, exists := result["limitations"]; exists {
			result["limitations"] = []string{"control_budget_truncated"}
		}
		result["truncated"] = true
		return result
	}
}

// buildV02ObserveResult keeps the full v0.2 observation response when it fits
// the control-message budget. Large accessibility trees (for example browser
// pages) fall back to a compact list of actionable/labeled elements that keeps
// each element's original index, plus the bounded v0.2 text rendering. The
// snapshot stored by handleObserve always retains the full observed tree, so
// actions can still target any index emitted in the observation text.
func buildV02ObserveResult(frame WireFrame, result map[string]any, elements []rtObservedElement) map[string]any {
	if attachV02ObservationText(frame, result, elements) {
		return result
	}
	compact := make([]map[string]any, 0, len(elements))
	for _, e := range elements {
		if isCompactObservedElement(e) {
			compact = append(compact, compactV02ElementResponse(e))
		}
	}
	result["elements"] = compact
	if attachV02ObservationText(frame, result, elements) {
		return result
	}
	for len(compact) > 0 {
		next := len(compact) - 64
		if next < 0 {
			next = 0
		}
		compact = compact[:next]
		result["elements"] = compact
		if attachV02ObservationText(frame, result, elements) {
			return result
		}
	}
	// Even a compact list cannot fit beside the text; the text alone still
	// carries original indices for actionable controls. attachV02ObservationText
	// guarantees the text itself fits beside the empty element list.
	if attachV02ObservationText(frame, result, elements) {
		return result
	}
	delete(result, "text")
	delete(result, "textTruncated")
	return result
}

func isCompactObservedElement(e rtObservedElement) bool {
	if hasActionableObservationPattern(e.Actions) || sanitizeObservationText(e.Name) != "" || strings.TrimSpace(e.Value) != "" || strings.TrimSpace(e.AutomationID) != "" {
		return true
	}
	role := e.ControlType
	if i := strings.LastIndex(role, "."); i >= 0 {
		role = role[i+1:]
	}
	switch role {
	case "Edit", "Button", "Hyperlink", "MenuItem", "ListItem", "TabItem",
		"CheckBox", "RadioButton", "ComboBox", "TreeItem", "DataItem",
		"SplitButton", "Slider", "Spinner", "ScrollBar":
		return true
	default:
		return false
	}
}

func compactV02ElementResponse(e rtObservedElement) map[string]any {
	out := map[string]any{
		"index":       int64(e.Index),
		"controlType": e.ControlType,
	}
	if e.AutomationID != "" {
		out["automationId"] = e.AutomationID
	}
	if e.Frame != (rtcore.Rect{}) &&
		sanitizeObservationText(e.Name) == "" &&
		strings.TrimSpace(e.Value) == "" &&
		strings.TrimSpace(e.AutomationID) == "" {
		// Keep geometry only for otherwise-unlabeled controls (for example a
		// browser's search field) so labeled content leaves room for text.
		out["frame"] = rectToMap(e.Frame)
	}
	if actions := compactObservationActions(e.Actions); len(actions) > 0 {
		out["actions"] = actions
	}
	if e.WindowHandle != nil {
		out["windowHandle"] = *e.WindowHandle
	}
	return out
}

func compactObservationActions(actions []string) []string {
	var out []string
	for _, action := range actions {
		switch action {
		case "ScrollIntoView", "Scroll":
			continue
		default:
			out = append(out, action)
		}
	}
	return out
}

// attachV02ObservationText adds the additive v0.2 text rendering of visible
// control names and values. Password values are already withheld by the
// PowerShell observation layer. The text is bounded both by the v0.2 byte
// budget and by the control-message wire limit; v0.1 responses never include it.
// It returns true when result encodes within the wire limit.
func attachV02ObservationText(frame WireFrame, result map[string]any, elements []rtObservedElement) bool {
	text := buildObservationText(elements)
	if text == "" {
		_, err := encodeWireResponse(WireResponse{ID: frame.ID, Result: result}, MaxControlMessageBytes)
		return err == nil
	}
	truncated := false
	if len(text) > rtproto.MaxObservationTextBytes {
		text = truncateUTF8Text(text, rtproto.MaxObservationTextBytes)
		truncated = true
	}
	for text != "" {
		result["text"] = text
		if truncated {
			result["textTruncated"] = true
		} else {
			delete(result, "textTruncated")
		}
		if _, err := encodeWireResponse(WireResponse{ID: frame.ID, Result: result}, MaxControlMessageBytes); err == nil {
			return true
		}
		next := len(text) - 512
		if next <= 0 {
			break
		}
		text = truncateUTF8Text(text, next)
		truncated = true
	}
	delete(result, "text")
	delete(result, "textTruncated")
	_, err := encodeWireResponse(WireResponse{ID: frame.ID, Result: result}, MaxControlMessageBytes)
	return err == nil
}

func buildObservationText(elements []rtObservedElement) string {
	var b strings.Builder
	for _, e := range elements {
		name := sanitizeObservationText(e.Name)
		value := sanitizeObservationText(e.Value)
		automationID := sanitizeObservationText(e.AutomationID)
		if name == "" && value == "" {
			actions := compactObservationActions(e.Actions)
			if len(actions) == 0 {
				continue
			}
			role := observationRole(e.ControlType)
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(e.Index))
			b.WriteString("] ")
			b.WriteString(role)
			if automationID != "" {
				b.WriteString(" automationId=")
				b.WriteString(automationID)
			}
			b.WriteString(" actions=")
			b.WriteString(strings.Join(actions, ","))
			b.WriteByte('\n')
			continue
		}
		role := observationRole(e.ControlType)
		b.WriteByte('[')
		b.WriteString(strconv.Itoa(e.Index))
		b.WriteString("] ")
		b.WriteString(role)
		if name != "" {
			b.WriteString(" name=")
			b.WriteString(name)
		}
		if value != "" && value != name {
			b.WriteString(" value=")
			b.WriteString(value)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func observationRole(controlType string) string {
	role := controlType
	if i := strings.LastIndex(role, "."); i >= 0 {
		role = role[i+1:]
	}
	role = sanitizeObservationText(role)
	if role == "" {
		role = "Element"
	}
	return role
}

func hasActionableObservationPattern(actions []string) bool {
	for _, action := range actions {
		switch action {
		case "Invoke", "Toggle", "Select", "SetValue", "Expand", "Collapse":
			return true
		}
	}
	return false
}

func sanitizeObservationText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(value))
	lastSpace := false
	for _, r := range value {
		switch r {
		case '\r', '\n', '\t':
			r = ' '
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		if r == ' ' {
			if lastSpace {
				continue
			}
			lastSpace = true
		} else {
			lastSpace = false
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func truncateUTF8Text(text string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(text) <= maxBytes {
		return text
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimRight(text[:cut], " \n")
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
