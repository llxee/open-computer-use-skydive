package localstate

import (
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DiagnosticsSchemaVersion is the stable version string for
	// DiagnosticsSnapshot.
	DiagnosticsSchemaVersion = "ocu.diagnostics.v1"
	// DefaultDiagnosticsCapacity is the default recent-events ring capacity
	// (docs recommend 500–1000 redacted events).
	DefaultDiagnosticsCapacity = 500

	maxDiagnosticAttrs       = 32
	maxDiagnosticKeyBytes    = 64
	maxDiagnosticValueBytes  = 256
	maxDiagnosticReasonBytes = 256
	maxDiagnosticIDBytes     = 128
)

// DiagnosticsEvent is one redacted runtime diagnostic event. It mirrors the
// structured log fields and intentionally has no field for prompts, bodies,
// raw params, or secrets; Attributes are additionally filtered/redacted.
type DiagnosticsEvent struct {
	Seq         uint64            `json:"seq,omitempty"`
	TimestampUs int64             `json:"timestampUs,omitempty"`
	Level       string            `json:"level,omitempty"`
	Component   string            `json:"component,omitempty"`
	SessionID   string            `json:"sessionId,omitempty"`
	Epoch       int64             `json:"epoch,omitempty"`
	Revision    int64             `json:"revision,omitempty"`
	ActionID    string            `json:"actionId,omitempty"`
	CommandID   string            `json:"commandId,omitempty"`
	TraceID     string            `json:"traceId,omitempty"`
	Event       string            `json:"event"`
	DurationUs  int64             `json:"durationUs,omitempty"`
	OCUCode     string            `json:"ocuCode,omitempty"`
	Reason      string            `json:"reason,omitempty"`
	Attributes  map[string]string `json:"attributes,omitempty"`
}

// DiagnosticsSnapshot is a bounded, redacted diagnostics view.
type DiagnosticsSnapshot struct {
	Version       string             `json:"version"`
	GeneratedAtUs int64              `json:"generatedAtUs"`
	Capacity      int                `json:"capacity"`
	RecentEvents  []DiagnosticsEvent `json:"recentEvents"`
}

// DiagnosticsRing is a thread-safe bounded ring of redacted events. Adding
// beyond capacity evicts the oldest events.
type DiagnosticsRing struct {
	mu       sync.Mutex
	capacity int
	events   []DiagnosticsEvent
	nextSeq  uint64
}

// NewDiagnosticsRing creates a ring with the given capacity (default 500 when
// capacity <= 0).
func NewDiagnosticsRing(capacity int) *DiagnosticsRing {
	if capacity <= 0 {
		capacity = DefaultDiagnosticsCapacity
	}
	return &DiagnosticsRing{capacity: capacity}
}

// Capacity returns the ring capacity.
func (r *DiagnosticsRing) Capacity() int { return r.capacity }

// Len returns the number of retained events.
func (r *DiagnosticsRing) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func sanitizeDiagnosticsEvent(in DiagnosticsEvent) DiagnosticsEvent {
	out := in
	out.Level = strings.ToLower(cleanText(in.Level, 16))
	if out.Level == "" {
		out.Level = "info"
	}
	out.Component = cleanText(in.Component, 64)
	out.Event = cleanText(in.Event, 64)
	if out.Event == "" {
		out.Event = "event"
	}
	out.SessionID = RedactText(in.SessionID, maxDiagnosticIDBytes)
	out.ActionID = RedactText(in.ActionID, maxDiagnosticIDBytes)
	out.CommandID = RedactText(in.CommandID, maxDiagnosticIDBytes)
	out.TraceID = RedactText(in.TraceID, maxDiagnosticIDBytes)
	out.OCUCode = RedactText(in.OCUCode, 64)
	out.Reason = RedactText(in.Reason, maxDiagnosticReasonBytes)
	if len(in.Attributes) == 0 {
		out.Attributes = nil
		return out
	}
	keys := make([]string, 0, len(in.Attributes))
	for k := range in.Attributes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > maxDiagnosticAttrs {
		keys = keys[:maxDiagnosticAttrs]
	}
	attrs := make(map[string]string, len(keys))
	for _, k := range keys {
		key := cleanText(k, maxDiagnosticKeyBytes)
		if key == "" {
			continue
		}
		if IsSensitiveKey(k) || IsSensitiveKey(key) {
			attrs[key] = redactedValue
			continue
		}
		attrs[key] = RedactText(in.Attributes[k], maxDiagnosticValueBytes)
	}
	if len(attrs) == 0 {
		out.Attributes = nil
	} else {
		out.Attributes = attrs
	}
	return out
}

func cloneDiagnosticsEvent(in DiagnosticsEvent) DiagnosticsEvent {
	out := in
	if in.Attributes != nil {
		out.Attributes = make(map[string]string, len(in.Attributes))
		for k, v := range in.Attributes {
			out.Attributes[k] = v
		}
	}
	return out
}

// Add sanitizes and appends an event, assigning a monotonically increasing
// sequence number and a timestamp when absent. The sanitized stored event is
// returned.
func (r *DiagnosticsRing) Add(evt DiagnosticsEvent) DiagnosticsEvent {
	sanitized := sanitizeDiagnosticsEvent(evt)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextSeq++
	sanitized.Seq = r.nextSeq
	if sanitized.TimestampUs == 0 {
		sanitized.TimestampUs = time.Now().UnixMicro()
	}
	if len(r.events) == r.capacity {
		copy(r.events, r.events[1:])
		r.events[len(r.events)-1] = cloneDiagnosticsEvent(sanitized)
	} else {
		r.events = append(r.events, cloneDiagnosticsEvent(sanitized))
		if len(r.events) > r.capacity {
			drop := len(r.events) - r.capacity
			r.events = append([]DiagnosticsEvent(nil), r.events[drop:]...)
		}
	}
	return sanitized
}

// Snapshot returns a bounded copy of retained events ordered oldest to newest.
func (r *DiagnosticsRing) Snapshot() DiagnosticsSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := make([]DiagnosticsEvent, len(r.events))
	for i, e := range r.events {
		events[i] = cloneDiagnosticsEvent(e)
	}
	return DiagnosticsSnapshot{
		Version:       DiagnosticsSchemaVersion,
		GeneratedAtUs: time.Now().UnixMicro(),
		Capacity:      r.capacity,
		RecentEvents:  events,
	}
}
