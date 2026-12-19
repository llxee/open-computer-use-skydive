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
	IncludeImage bool `json:"includeImage,omitempty"`
}

type observeFields struct {
	SnapshotID          *string          `json:"snapshotId,omitempty"`
	ObservationRevision *int64           `json:"observationRevision,omitempty"`
	GeometryRevision    *int64           `json:"geometryRevision,omitempty"`
	ObservedAt          *string          `json:"observedAt,omitempty"`
	ObservedAtUs        *int64           `json:"observedAtUs,omitempty"`
	Text                *string          `json:"text,omitempty"`
	FocusedSummary      *string          `json:"focusedSummary,omitempty"`
	SelectedText        *string          `json:"selectedText,omitempty"`
	Image               *imageFrameJSON  `json:"image,omitempty"`
	Snapshot            *json.RawMessage `json:"snapshot,omitempty"`
	Observation         *json.RawMessage `json:"observation,omitempty"`
}

// Observe calls the runtime observe RPC and maps its snapshot/observation
// payload into agentbackend.Observation. The request maps IncludeImage to the
// optional includeImage field (omitted when false for closed-schema
// compatibility).
func (a *AgentRuntimeAdapter) Observe(ctx context.Context, req agentbackend.ObserveRequest) (agentbackend.Observation, error) {
	if a.isClosed() {
		return agentbackend.Observation{}, closedf("adapter is closed")
	}
	raw, err := a.callRaw(ctx, "observe", observeParams{IncludeImage: req.IncludeImage})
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

	obs := agentbackend.Observation{
		SnapshotID:          *snapshotID,
		ObservationRevision: *obsRev,
		GeometryRevision:    *geomRev,
		ObservedAt:          observedAt,
		Text:                text,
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
