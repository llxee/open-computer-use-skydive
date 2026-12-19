package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

// Defaults for AgentRuntimeAdapter bounds.
const (
	DefaultStreamPrefix       = "agent"
	DefaultMaxImageBytes      = 16 << 20 // per-frame encoded bytes
	DefaultMaxImageTotalBytes = 32 << 20 // per images.pull response
	DefaultMaxImageFrames     = 8
	maxStreamPrefixLen        = 32
)

// AgentRuntimeOptions configures an AgentRuntimeAdapter. Zero values select
// the documented defaults.
type AgentRuntimeOptions struct {
	// StreamPrefix prefixes generated per-action stream IDs ("agent-1", ...).
	// It must match [A-Za-z0-9_-]{1,32}.
	StreamPrefix string
	// Now is the clock used for event timestamps and as the fallback when an
	// observe response omits its observation time. Defaults to time.Now.
	Now func() time.Time
	// MaxImageBytes caps decoded bytes per image frame. Defaults to 16 MiB.
	MaxImageBytes int
	// MaxImageTotalBytes caps decoded bytes per images.pull response.
	// Defaults to 32 MiB (or MaxImageBytes if that is larger).
	MaxImageTotalBytes int
	// MaxImageFrames caps the number of frames accepted in one images.pull
	// response. Defaults to 8.
	MaxImageFrames int
	// WindowID optionally pins observations without an explicit WindowID to
	// one top-level window. Zero lets the runtime choose its default window.
	WindowID int64
	// MaxElements caps UI elements returned by observe (1..1000). Zero uses
	// the runtime default.
	MaxElements int
	// TextLimit caps observation summary/select text (1..10000). Zero uses the
	// runtime default.
	TextLimit int
}

// SessionState is the latest sanitized session.state notification.
type SessionState struct {
	SessionID       string `json:"sessionId,omitempty"`
	Epoch           int64  `json:"epoch,omitempty"`
	SessionRevision int64  `json:"sessionRevision,omitempty"`
	Phase           string `json:"phase,omitempty"`
	Media           string `json:"media,omitempty"`
	Execution       string `json:"execution,omitempty"`
	Control         string `json:"control,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// AgentRuntimeAdapter implements agentbackend.RuntimeAdapter over a
// ControlTransport. It performs protocol mapping only; it never starts
// processes, captures media or touches the desktop.
type AgentRuntimeAdapter struct {
	transport ControlTransport
	opts      AgentRuntimeOptions

	mu               sync.Mutex
	nextStream       uint64
	actionsByAgent   map[string]*actionMapping
	actionsByRuntime map[string]*actionMapping
	sessionState     *SessionState
	closed           bool

	hubMu  sync.Mutex
	hub    *notificationHub
	hubErr error
}

var _ agentbackend.RuntimeAdapter = (*AgentRuntimeAdapter)(nil)

// NewAgentRuntimeAdapter constructs an adapter over transport. It validates
// options and performs no I/O; the notification subscription is opened lazily
// on the first SubmitAction or SubscribeEvents call.
func NewAgentRuntimeAdapter(transport ControlTransport, opts AgentRuntimeOptions) (*AgentRuntimeAdapter, error) {
	if transport == nil {
		return nil, invalidParamsf("transport is required")
	}
	if opts.StreamPrefix == "" {
		opts.StreamPrefix = DefaultStreamPrefix
	}
	if !validStreamPrefix(opts.StreamPrefix) {
		return nil, invalidParamsf("StreamPrefix must match [A-Za-z0-9_-]{1,%d}", maxStreamPrefixLen)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxImageBytes < 0 || opts.MaxImageTotalBytes < 0 || opts.MaxImageFrames < 0 {
		return nil, invalidParamsf("image bounds must not be negative")
	}
	if opts.WindowID < 0 {
		return nil, invalidParamsf("WindowID must not be negative")
	}
	if opts.MaxElements < 0 || opts.MaxElements > 1000 {
		return nil, invalidParamsf("MaxElements must be between 0 and 1000")
	}
	if opts.TextLimit < 0 || opts.TextLimit > 10000 {
		return nil, invalidParamsf("TextLimit must be between 0 and 10000")
	}
	if opts.MaxImageBytes == 0 {
		opts.MaxImageBytes = DefaultMaxImageBytes
	}
	if opts.MaxImageTotalBytes == 0 {
		opts.MaxImageTotalBytes = DefaultMaxImageTotalBytes
		if opts.MaxImageBytes > opts.MaxImageTotalBytes {
			opts.MaxImageTotalBytes = opts.MaxImageBytes
		}
	} else if opts.MaxImageTotalBytes < opts.MaxImageBytes {
		return nil, invalidParamsf("MaxImageTotalBytes must be >= MaxImageBytes")
	}
	if opts.MaxImageFrames == 0 {
		opts.MaxImageFrames = DefaultMaxImageFrames
	}
	return &AgentRuntimeAdapter{
		transport:        transport,
		opts:             opts,
		actionsByAgent:   make(map[string]*actionMapping),
		actionsByRuntime: make(map[string]*actionMapping),
	}, nil
}

func validStreamPrefix(prefix string) bool {
	if len(prefix) == 0 || len(prefix) > maxStreamPrefixLen {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func (a *AgentRuntimeAdapter) now() time.Time {
	return a.opts.Now().UTC()
}

// Close cancels the notification subscription and closes subscriber channels.
// It is safe to call multiple times.
func (a *AgentRuntimeAdapter) Close() error {
	a.mu.Lock()
	already := a.closed
	a.closed = true
	a.mu.Unlock()

	a.hubMu.Lock()
	hub := a.hub
	a.hub = nil
	a.hubMu.Unlock()
	if hub != nil {
		hub.close()
	}
	if already {
		return nil
	}
	return nil
}

func (a *AgentRuntimeAdapter) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

func (a *AgentRuntimeAdapter) ensureHub() (*notificationHub, error) {
	a.hubMu.Lock()
	defer a.hubMu.Unlock()
	if a.isClosed() {
		return nil, closedf("adapter is closed")
	}
	if a.hub != nil {
		return a.hub, nil
	}
	if a.hubErr != nil {
		return nil, a.hubErr
	}
	hub, err := newNotificationHub(context.Background(), a.transport, a.noteNotification)
	if err != nil {
		a.hubErr = err
		return nil, err
	}
	a.hub = hub
	return hub, nil
}

func (a *AgentRuntimeAdapter) callRaw(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var raw json.RawMessage
	if err := a.transport.Call(ctx, method, params, &raw); err != nil {
		return nil, wrapCallError(method, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, malformedf("%s returned an empty response", method)
	}
	return raw, nil
}

// SessionState returns the latest sanitized session.state notification, if
// one has been observed.
func (a *AgentRuntimeAdapter) SessionState() (SessionState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessionState == nil {
		return SessionState{}, false
	}
	return *a.sessionState, true
}

type observeParams struct {
	IncludeImage bool  `json:"includeImage,omitempty"`
	WindowID     int64 `json:"windowId,omitempty"`
	MaxElements  int   `json:"maxElements,omitempty"`
	TextLimit    int   `json:"textLimit,omitempty"`
}

type observeRectJSON struct {
	X      *int64 `json:"x"`
	Y      *int64 `json:"y"`
	Width  *int64 `json:"width"`
	Height *int64 `json:"height"`
}

type observeElementJSON struct {
	Index        *int             `json:"index"`
	RuntimeID    []string         `json:"runtimeId,omitempty"`
	ControlType  *string          `json:"controlType,omitempty"`
	AutomationID *string          `json:"automationId,omitempty"`
	NameDigest   *string          `json:"nameDigest,omitempty"`
	Actions      []string         `json:"actions,omitempty"`
	Frame        *observeRectJSON `json:"frame,omitempty"`
	WindowHandle *int64           `json:"windowHandle,omitempty"`
}

type observeFields struct {
	SnapshotID          *string               `json:"snapshotId,omitempty"`
	ObservationRevision *int64                `json:"observationRevision,omitempty"`
	GeometryRevision    *int64                `json:"geometryRevision,omitempty"`
	ObservedAt          *string               `json:"observedAt,omitempty"`
	ObservedAtUs        *int64                `json:"observedAtUs,omitempty"`
	WindowID            *int64                `json:"windowId,omitempty"`
	Text                *string               `json:"text,omitempty"`
	FocusedSummary      *string               `json:"focusedSummary,omitempty"`
	SelectedText        *string               `json:"selectedText,omitempty"`
	Elements            *[]observeElementJSON `json:"elements,omitempty"`
	Image               *imageFrameJSON       `json:"image,omitempty"`
	Snapshot            *json.RawMessage      `json:"snapshot,omitempty"`
	Observation         *json.RawMessage      `json:"observation,omitempty"`
}

// Observe calls the runtime observe RPC and maps its snapshot/observation
// payload into agentbackend.Observation. The request maps IncludeImage to the
// optional includeImage field (omitted when false for closed-schema
// compatibility).
func (a *AgentRuntimeAdapter) Observe(ctx context.Context, req agentbackend.ObserveRequest) (agentbackend.Observation, error) {
	if a.isClosed() {
		return agentbackend.Observation{}, closedf("adapter is closed")
	}
	if req.WindowID < 0 {
		return agentbackend.Observation{}, invalidParamsf("observe windowId must not be negative")
	}
	windowID := req.WindowID
	if windowID == 0 {
		windowID = a.opts.WindowID
	}
	raw, err := a.callRaw(ctx, "observe", observeParams{
		IncludeImage: req.IncludeImage,
		WindowID:     windowID,
		MaxElements:  a.opts.MaxElements,
		TextLimit:    a.opts.TextLimit,
	})
	if err != nil {
		return agentbackend.Observation{}, err
	}
	return a.parseObserveResponse(raw)
}

func (a *AgentRuntimeAdapter) parseObserveResponse(raw json.RawMessage) (agentbackend.Observation, error) {
	var top observeFields
	if err := decodeJSONInto(raw, &top, "observe response"); err != nil {
		return agentbackend.Observation{}, err
	}
	var snapFields, obsFields observeFields
	if top.Snapshot != nil {
		trimmed := bytes.TrimSpace(*top.Snapshot)
		if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			if err := decodeJSONInto(trimmed, &snapFields, "observe response snapshot"); err != nil {
				return agentbackend.Observation{}, err
			}
		}
	}
	if top.Observation != nil {
		trimmed := bytes.TrimSpace(*top.Observation)
		if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			if err := decodeJSONInto(trimmed, &obsFields, "observe response observation"); err != nil {
				return agentbackend.Observation{}, err
			}
		}
	}

	snapshotID := firstStringPtr(top.SnapshotID, snapFields.SnapshotID, obsFields.SnapshotID)
	if snapshotID == nil || *snapshotID == "" {
		return agentbackend.Observation{}, malformedf("observe response is missing snapshotId")
	}
	obsRev := firstInt64Ptr(top.ObservationRevision, snapFields.ObservationRevision, obsFields.ObservationRevision)
	if obsRev == nil {
		return agentbackend.Observation{}, malformedf("observe response is missing observationRevision")
	}
	if *obsRev < 0 {
		return agentbackend.Observation{}, malformedf("observe response observationRevision must not be negative")
	}
	geomRev := firstInt64Ptr(top.GeometryRevision, snapFields.GeometryRevision, obsFields.GeometryRevision)
	if geomRev == nil {
		return agentbackend.Observation{}, malformedf("observe response is missing geometryRevision")
	}
	if *geomRev < 0 {
		return agentbackend.Observation{}, malformedf("observe response geometryRevision must not be negative")
	}

	observedAt, err := a.parseObservedAt(&top, &snapFields, &obsFields)
	if err != nil {
		return agentbackend.Observation{}, err
	}

	text := ""
	if t := firstStringPtr(top.Text, obsFields.Text, snapFields.Text); t != nil {
		text = *t
	}
	if text == "" {
		if t := firstStringPtr(top.FocusedSummary, snapFields.FocusedSummary, obsFields.FocusedSummary); t != nil && *t != "" {
			text = *t
		} else if t := firstStringPtr(top.SelectedText, snapFields.SelectedText, obsFields.SelectedText); t != nil {
			text = *t
		}
	}

	windowID := int64(0)
	if w := firstInt64Ptr(top.WindowID, snapFields.WindowID, obsFields.WindowID); w != nil {
		if *w < 0 {
			return agentbackend.Observation{}, malformedf("observe response windowId must not be negative")
		}
		windowID = *w
	}
	var elements []agentbackend.ObservationElement
	var rawElements *[]observeElementJSON
	switch {
	case top.Elements != nil:
		rawElements = top.Elements
	case obsFields.Elements != nil:
		rawElements = obsFields.Elements
	case snapFields.Elements != nil:
		rawElements = snapFields.Elements
	}
	if rawElements != nil {
		parsed, err := parseObserveElements(*rawElements)
		if err != nil {
			return agentbackend.Observation{}, err
		}
		elements = parsed
	}

	obs := agentbackend.Observation{
		SnapshotID:          *snapshotID,
		ObservationRevision: *obsRev,
		GeometryRevision:    *geomRev,
		ObservedAt:          observedAt,
		WindowID:            windowID,
		Text:                text,
		Elements:            elements,
	}

	var image *imageFrameJSON
	switch {
	case top.Image != nil:
		image = top.Image
	case snapFields.Image != nil:
		image = snapFields.Image
	case obsFields.Image != nil:
		image = obsFields.Image
	}
	if image != nil {
		ref, err := decodeImageFrameJSON(*image, a.opts.MaxImageBytes)
		if err != nil {
			return agentbackend.Observation{}, err
		}
		obs.Image = &ref
	}
	return obs, nil
}

func parseObserveElements(raw []observeElementJSON) ([]agentbackend.ObservationElement, error) {
	if len(raw) > 1000 {
		return nil, malformedf("observe response elements exceed 1000 entries")
	}
	out := make([]agentbackend.ObservationElement, 0, len(raw))
	for _, item := range raw {
		if item.Index == nil || *item.Index < 0 || *item.Index > 100000 {
			return nil, malformedf("observe response element has an invalid index")
		}
		el := agentbackend.ObservationElement{
			Index:        *item.Index,
			RuntimeID:    append([]string(nil), item.RuntimeID...),
			ControlType:  stringPtrValue(item.ControlType),
			AutomationID: stringPtrValue(item.AutomationID),
			NameDigest:   stringPtrValue(item.NameDigest),
		}
		if len(el.ControlType) > 128 || len(el.AutomationID) > 512 || len(el.NameDigest) > 512 {
			return nil, malformedf("observe response element metadata is too long")
		}
		if len(item.Actions) > 16 {
			return nil, malformedf("observe response element has too many actions")
		}
		for _, action := range item.Actions {
			switch action {
			case "Invoke", "Toggle", "Select", "ScrollIntoView", "Scroll", "SetValue", "Expand", "Collapse":
			default:
				return nil, malformedf("observe response element action is invalid")
			}
		}
		el.Actions = append([]string(nil), item.Actions...)
		if item.WindowHandle != nil {
			v := *item.WindowHandle
			el.WindowHandle = &v
		}
		if item.Frame != nil {
			rect, err := parseObserveRect(item.Frame)
			if err != nil {
				return nil, err
			}
			el.Frame = rect
		}
		out = append(out, el)
	}
	return out, nil
}

func stringPtrValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func parseObserveRect(raw *observeRectJSON) (*agentbackend.ObservationRect, error) {
	if raw == nil || raw.X == nil || raw.Y == nil || raw.Width == nil || raw.Height == nil {
		return nil, malformedf("observe response element frame is incomplete")
	}
	vals := []int64{*raw.X, *raw.Y, *raw.Width, *raw.Height}
	const maxInt = int64(^uint(0) >> 1)
	for i, v := range vals {
		if v < -maxInt || v > maxInt || (i >= 2 && v < 0) {
			return nil, malformedf("observe response element frame is out of range")
		}
	}
	return &agentbackend.ObservationRect{
		X:      int(*raw.X),
		Y:      int(*raw.Y),
		Width:  int(*raw.Width),
		Height: int(*raw.Height),
	}, nil
}

func (a *AgentRuntimeAdapter) parseObservedAt(fields ...*observeFields) (time.Time, error) {
	for _, f := range fields {
		if f == nil || f.ObservedAt == nil {
			continue
		}
		v := *f.ObservedAt
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return time.Time{}, malformedf("observe response observedAt must be RFC3339")
		}
		return t.UTC(), nil
	}
	for _, f := range fields {
		if f == nil || f.ObservedAtUs == nil {
			continue
		}
		us := *f.ObservedAtUs
		if us < 0 {
			return time.Time{}, malformedf("observe response observedAtUs must not be negative")
		}
		return time.UnixMicro(us).UTC(), nil
	}
	return a.now(), nil
}

func firstStringPtr(ptrs ...*string) *string {
	for _, p := range ptrs {
		if p != nil {
			return p
		}
	}
	return nil
}

func firstInt64Ptr(ptrs ...*int64) *int64 {
	for _, p := range ptrs {
		if p != nil {
			return p
		}
	}
	return nil
}

func (a *AgentRuntimeAdapter) String() string {
	return fmt.Sprintf("AgentRuntimeAdapter{prefix=%s}", a.opts.StreamPrefix)
}
