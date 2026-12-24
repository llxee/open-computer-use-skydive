package agentbackend

import (
	"context"
	"fmt"
	"time"
)

// RuntimeAdapter is the only boundary through which the agent backend
// observes the screen/UI, requests images, submits/cancels structured actions
// and receives runtime events (including consent decisions). Implementations
// live on the trusted local side and talk to the runtime through its public
// interface; the agent backend never invokes PowerShell, helpers or OS input
// directly.
type RuntimeAdapter interface {
	ObservationRuntime
	ActionRuntime
	EventRuntime
}

// ObservationRuntime provides observations and turn-gated image retrieval.
type ObservationRuntime interface {
	Observe(ctx context.Context, req ObserveRequest) (Observation, error)
	RequestImages(ctx context.Context, req ImageRequest) ([]ImageRef, error)
}

// ImageResultRuntime is an optional additive capability implemented by runtime
// adapters that can return response-level image-pull metadata alongside the
// frames. It never replaces ObservationRuntime.RequestImages; callers may fall
// back to RequestImages when an adapter does not implement it.
type ImageResultRuntime interface {
	RequestImagesResult(ctx context.Context, req ImageRequest) (ImageResult, error)
}

// ImageResult is the result of one image pull: the decoded frames plus
// optional response-level historical-window metadata. Meta is nil for
// non-window requests. Image bytes remain only in Images[i].Data.
type ImageResult struct {
	InputGuard *Observation   `json:"-"` // minimal desktop safety metadata bound to this frame pull
	Images     []ImageRef     `json:"images"`
	Meta       *ImagePullMeta `json:"meta,omitempty"`
}

// ImagePullMeta is bounded response-level metadata for a historical window
// image request. DegradedReasons are sanitized tokens and are model context
// only; this struct is never exposed in status events or logs.
type ImagePullMeta struct {
	Kind               ImageRequestKind `json:"kind"`
	RequestedWindowMs  int              `json:"requestedWindowMs,omitempty"`
	EndMs              int              `json:"endMs,omitempty"`
	AvailableWindowMs  int64            `json:"availableWindowMs,omitempty"`
	OldestCapturedAtUs int64            `json:"oldestCapturedAtUs,omitempty"`
	NewestCapturedAtUs int64            `json:"newestCapturedAtUs,omitempty"`
	Truncated          bool             `json:"truncated,omitempty"`
	Degraded           bool             `json:"degraded,omitempty"`
	DegradedReasons    []string         `json:"degradedReasons,omitempty"`
	StaleGeometry      bool             `json:"staleGeometry,omitempty"`
}

// ActionRuntime submits and cancels structured actions. SubmitAction returns
// an ActionResult with Status=awaiting_consent and a ConsentRequest when the
// runtime needs real UI consent; later consent decisions/action results arrive
// through SubscribeEvents. For known pre-dispatch failures adapters should
// return ActionResult{Status: failed, Delivery: not_started}; a non-nil error
// or unknown/partial delivery on a write action is treated as uncertain
// delivery and is never auto-retried. CancelAction must be idempotent and safe
// to call even if the action has not yet been observed by the runtime;
// implementations should treat unknown action IDs as no-ops.
type ActionRuntime interface {
	SubmitAction(ctx context.Context, action Action) (ActionResult, error)
	CancelAction(ctx context.Context, actionID string, reason string) error
}

// EventRuntime exposes runtime events for action resolution and consent
// decisions. The returned channel may be closed when the runtime session ends;
// implementations should close it when ctx is done.
type EventRuntime interface {
	SubscribeEvents(ctx context.Context) (<-chan RuntimeEvent, error)
}

// OverlayRuntime is an optional additive capability implemented by runtime
// adapters that can display model-authored overlay messages/graphics. It is
// not an OS input action: successful delivery means the local overlay UI
// accepted the message for rendering, never that the user read or replied.
type OverlayRuntime interface {
	ShowOverlay(ctx context.Context, msg OverlayMessage) (OverlayResult, error)
}

// ObserveRequest requests an observation snapshot. The backend keeps visual
// context on the separate image path (RequestImages) by default.
type ObserveRequest struct {
	IncludeImage bool `json:"includeImage,omitempty"`
	// WindowID optionally selects a specific top-level window for observation.
	// Zero lets the runtime choose its default (foreground/current).
	WindowID int64 `json:"windowId,omitempty"`
	// Scope optionally selects an additive v0.2 observation scope:
	// "window" (default v0.1-compatible behavior), "desktop" (virtual screen,
	// foreground window, visible top-level windows, taskbar/Start shell
	// elements) or "auto" (the runtime's current explicit window binding when
	// present, otherwise the desktop snapshot). Empty keeps existing behavior.
	Scope string `json:"scope,omitempty"`
}

// ImageRequestKind selects the image pull strategy.
type ImageRequestKind string

const (
	ImageLatest ImageRequestKind = "latest"
	ImageLastN  ImageRequestKind = "last_n"
	ImageWindow ImageRequestKind = "window"
)

// Historical image-window request bounds. A window request returns frames
// captured within the requested trailing time window (ending EndMs before the
// newest buffered frame), up to MaxFrames.
const (
	DefaultImageWindowMs     = 30000
	MinImageWindowMs         = 100
	MaxImageWindowMs         = 30000
	DefaultImageWindowFrames = 8
	MaxImageWindowFrames     = 16
)

// ImageRequest is a turn-gated pull request for buffered runtime images.
type ImageRequest struct {
	Kind      ImageRequestKind `json:"kind"`
	Count     int              `json:"count,omitempty"`
	WindowMs  int              `json:"windowMs,omitempty"`
	EndMs     int              `json:"endMs,omitempty"`
	MaxFrames int              `json:"maxFrames,omitempty"`
}

// ImageRef is one image frame reference plus metadata. Data is never included
// in status, events or logs.
type ImageRef struct {
	FrameID                uint64   `json:"frameId"`
	PTSus                  int64    `json:"ptsUs"`
	CapturedAtUs           int64    `json:"capturedAtUs,omitempty"`
	GeometryRevision       int64    `json:"geometryRevision"`
	SourceWidth            int      `json:"sourceWidth"`
	SourceHeight           int      `json:"sourceHeight"`
	ImageWidth             int      `json:"imageWidth"`
	ImageHeight            int      `json:"imageHeight"`
	ScalePercent           int      `json:"scalePercent"`
	Format                 string   `json:"format"`
	StaleGeometry          bool     `json:"staleGeometry,omitempty"`
	HistoryDegraded        bool     `json:"historyDegraded,omitempty"`
	HistoryDegradedReasons []string `json:"historyDegradedReasons,omitempty"`
	WindowRequestedMs      int      `json:"windowRequestedMs,omitempty"`
	WindowAvailableMs      int64    `json:"windowAvailableMs,omitempty"`
	// Freshness metadata is model-context only and never sent on the runtime
	// wire. CaptureEpoch is the backend observation/action watermark when the
	// frame was accepted; AfterActionID names the write action the frame is
	// evidence for; ObservedAfterAction is true only for an accepted fresh
	// frame; Stale marks a frame older than the required watermark.
	CaptureEpoch        uint64 `json:"-"`
	AfterActionID       string `json:"-"`
	ObservedAfterAction bool   `json:"-"`
	Stale               bool   `json:"-"`
	Data                []byte `json:"-"`
}

// SizeBytes returns the in-memory payload size without exposing the bytes.
func (i ImageRef) SizeBytes() int { return len(i.Data) }

// String avoids printing image bytes and is safe for debugging output.
func (i ImageRef) String() string {
	return fmt.Sprintf("ImageRef{frame=%d,ptsUs=%d,size=%dx%d,source=%dx%d,scale=%d%%,format=%s,bytes=%d}",
		i.FrameID, i.PTSus, i.ImageWidth, i.ImageHeight, i.SourceWidth, i.SourceHeight,
		i.ScalePercent, i.Format, len(i.Data))
}

// ObservationRect is a screen-space rectangle in physical pixels for a
// structured observation element. It is model context only.
type ObservationRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ObservationElement is one sanitized UI Automation element from an
// observation. Names are represented only by digest; automation IDs and
// control types are structural metadata. Elements are model context and are
// never included in status, events or logs.
type ObservationElement struct {
	Index        int              `json:"index"`
	RuntimeID    []string         `json:"runtimeId,omitempty"`
	ControlType  string           `json:"controlType,omitempty"`
	AutomationID string           `json:"automationId,omitempty"`
	NameDigest   string           `json:"nameDigest,omitempty"`
	Name         string           `json:"name,omitempty"`
	Actions      []string         `json:"actions,omitempty"`
	Frame        *ObservationRect `json:"frame,omitempty"`
	WindowHandle *int64           `json:"windowHandle,omitempty"`
	WindowID     int64            `json:"windowId,omitempty"`
}

// ObservationWindow is one bounded top-level desktop window summary from a
// desktop-scope observation. Titles/names are sanitized, truncated metadata.
type ObservationWindow struct {
	WindowID    int64            `json:"windowId"`
	PID         int              `json:"pid"`
	ProcessName string           `json:"processName,omitempty"`
	WindowTitle string           `json:"windowTitle,omitempty"`
	WindowClass string           `json:"windowClass,omitempty"`
	Bounds      *ObservationRect `json:"bounds,omitempty"`
	Enabled     bool             `json:"enabled,omitempty"`
	Hosted      bool             `json:"hosted,omitempty"`
	Minimized   bool             `json:"minimized,omitempty"`
	Foreground  bool             `json:"foreground,omitempty"`
	HasTaskbar  bool             `json:"hasTaskbar,omitempty"`
	ShellRole   string           `json:"shellRole,omitempty"`
}

// ObservationDesktop carries the additive desktop/window-set fields of a
// desktop-scope observation (virtual screen bounds, foreground summary,
// visible top-level windows and shell surface presence).
type ObservationDesktop struct {
	VirtualScreen      ObservationRect     `json:"virtualScreen"`
	ForegroundWindow   *ObservationWindow  `json:"foregroundWindow,omitempty"`
	Windows            []ObservationWindow `json:"windows,omitempty"`
	TaskbarPresent     bool                `json:"taskbarPresent"`
	TaskbarWindowIDs   []int64             `json:"taskbarWindowIds,omitempty"`
	StartMenuVisible   bool                `json:"startMenuVisible"`
	StartMenuWindowIDs []int64             `json:"startMenuWindowIds,omitempty"`
	DesktopPresent     bool                `json:"desktopPresent"`
	DesktopWindowIDs   []int64             `json:"desktopWindowIds,omitempty"`
	Truncated          bool                `json:"truncated,omitempty"`
	Limitations        []string            `json:"limitations,omitempty"`
}

// Observation is a UI/page observation. Text is sensitive model context and is
// never included in status, events or logs.
type Observation struct {
	SnapshotID          string              `json:"snapshotId"`
	ObservationRevision int64               `json:"observationRevision"`
	GeometryRevision    int64               `json:"geometryRevision"`
	ObservedAt          time.Time           `json:"observedAt"`
	WindowID            int64               `json:"-"`
	Scope               string              `json:"scope,omitempty"`
	BoundWindowID       int64               `json:"boundWindowId,omitempty"`
	Desktop             *ObservationDesktop `json:"desktop,omitempty"`
	Text                string              `json:"-"`
	// Summary is a bounded, model-generated brief description of the current
	// screenshot. It travels with this observation into history so later steps
	// can recall what the image showed without re-reading old screenshots.
	Summary  string               `json:"-"`
	Elements []ObservationElement `json:"-"`
	Image    *ImageRef            `json:"-"`
	// Freshness metadata is bounded, non-sensitive model context only and is
	// never serialized on the runtime wire. CaptureEpoch identifies the
	// backend source/action watermark; AfterActionID names the write action
	// this observation follows; ObservedAfterAction is true only when the
	// observation was accepted as newer than the pre-action baseline; Stale
	// marks an old/late observation that cannot serve as post-action evidence.
	CaptureEpoch        uint64 `json:"-"`
	AfterActionID       string `json:"-"`
	ObservedAfterAction bool   `json:"-"`
	Stale               bool   `json:"-"`
}

// String avoids printing page/UI text or image bytes.
func (o Observation) String() string {
	return fmt.Sprintf("Observation{snapshot=%s,scope=%s,obsRev=%d,geomRev=%d,hasText=%t,hasSummary=%t,hasImage=%t}",
		o.SnapshotID, o.Scope, o.ObservationRevision, o.GeometryRevision, o.Text != "", o.Summary != "", o.Image != nil)
}

// ActionType is a structured, allow-listed action type.
type ActionType string

const (
	ActionClick     ActionType = "click"
	ActionHover     ActionType = "hover"
	ActionMove      ActionType = "move"
	ActionTypeText  ActionType = "type_text"
	ActionPressKey  ActionType = "press_key"
	ActionSetValue  ActionType = "set_value"
	ActionScroll    ActionType = "scroll"
	ActionDrag      ActionType = "drag"
	ActionLaunchApp ActionType = "launch_app"
	ActionFocus     ActionType = "focus"
	ActionWait      ActionType = "wait"
)

// Action is a structured action produced by the model. Target and Params are
// passed to the runtime adapter; they never appear in status/events.
type Action struct {
	ID     string         `json:"id,omitempty"`
	TurnID uint64         `json:"turnId,omitempty"`
	Step   int            `json:"step,omitempty"`
	Type   ActionType     `json:"type"`
	Target map[string]any `json:"target,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// IsWrite reports whether the action can mutate UI/application state. It is
// deliberately conservative: only wait is classified as non-mutating; unknown
// actions are treated as writes.
func (a Action) IsWrite() bool {
	return a.Type != ActionWait
}

// String avoids printing target/params values (which can contain typed text).
func (a Action) String() string {
	return fmt.Sprintf("Action{id=%s,type=%s}", a.ID, a.Type)
}

// ActionStatus is the terminal or awaiting status reported for an action.
type ActionStatus string

const (
	ActionStatusAwaitingConsent ActionStatus = "awaiting_consent"
	ActionStatusDelivered       ActionStatus = "delivered"
	ActionStatusFailed          ActionStatus = "failed"
	ActionStatusDenied          ActionStatus = "denied"
	ActionStatusCancelled       ActionStatus = "cancelled"
	ActionStatusInterrupted     ActionStatus = "interrupted"
	ActionStatusTimeout         ActionStatus = "timeout"
	ActionStatusUnknown         ActionStatus = "unknown"
)

// DeliveryStatus reports whether an action reached the input backend.
type DeliveryStatus string

const (
	DeliveryNotStarted DeliveryStatus = "not_started"
	DeliveryDelivered  DeliveryStatus = "delivered"
	DeliveryPartial    DeliveryStatus = "partial"
	DeliveryUnknown    DeliveryStatus = "unknown"
)

// ConsentRequest is a runtime/UI consent challenge. It is never auto-approved
// by the agent backend and never included in status events.
type ConsentRequest struct {
	ID        string    `json:"id"`
	ActionID  string    `json:"actionId"`
	Risk      string    `json:"risk,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitempty"`
}

// ConsentDecision is the user/UI decision delivered by the runtime.
type ConsentDecision string

const (
	ConsentApproved  ConsentDecision = "approved"
	ConsentDenied    ConsentDecision = "denied"
	ConsentTimedOut  ConsentDecision = "timed_out"
	ConsentCancelled ConsentDecision = "cancelled"
	ConsentError     ConsentDecision = "error"
)

// WindowDiscovery summarizes the runtime's bounded window discovery result for
// a desktopPoint/desktopElement click. It is model context only and never
// placed in status snapshots/events or logs.
type WindowDiscovery struct {
	Status            string `json:"status,omitempty"`
	WindowFound       bool   `json:"windowFound,omitempty"`
	Reused            bool   `json:"reused,omitempty"`
	NewWindow         bool   `json:"newWindow,omitempty"`
	ForegroundChanged bool   `json:"foregroundChanged,omitempty"`
	WaitedMs          int64  `json:"waitedMs,omitempty"`
	WindowID          int64  `json:"windowId,omitempty"`
}

// ActionResult is returned by SubmitAction or delivered by a RuntimeEvent.
// ErrorMessage, Observation and WindowDiscovery are model context only and
// never placed in status snapshots/events.
type ActionResult struct {
	ActionID        string           `json:"actionId"`
	Status          ActionStatus     `json:"status"`
	Delivery        DeliveryStatus   `json:"delivery"`
	ErrorCode       string           `json:"errorCode,omitempty"`
	ErrorMessage    string           `json:"errorMessage,omitempty"`
	Observation     *Observation     `json:"-"`
	Consent         *ConsentRequest  `json:"-"`
	WindowDiscovery *WindowDiscovery `json:"-"`
	BoundWindowID   int64            `json:"-"`
}

// String avoids printing ErrorMessage, window discovery details or observation content.
func (r ActionResult) String() string {
	return fmt.Sprintf("ActionResult{action=%s,status=%s,delivery=%s,code=%s}",
		r.ActionID, r.Status, r.Delivery, r.ErrorCode)
}

// RuntimeEventKind identifies events emitted by the runtime adapter.
type RuntimeEventKind string

const (
	RuntimeEventConsentDecided RuntimeEventKind = "consent_decided"
	RuntimeEventActionResult   RuntimeEventKind = "action_result"
	RuntimeEventError          RuntimeEventKind = "error"
)

// RuntimeEvent carries action resolution or consent decisions. ActionID should
// be set for action/consent events; ConsentID is used as a fallback lookup.
type RuntimeEvent struct {
	Kind      RuntimeEventKind `json:"kind"`
	ActionID  string           `json:"actionId,omitempty"`
	ConsentID string           `json:"consentId,omitempty"`
	Decision  ConsentDecision  `json:"decision,omitempty"`
	Result    *ActionResult    `json:"result,omitempty"`
	ErrorCode string           `json:"errorCode,omitempty"`
	At        time.Time        `json:"at,omitempty"`
}
