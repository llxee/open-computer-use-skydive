package runtimeadapters

import (
	"context"
	"encoding/json"
)

// Notification is one server-to-client notification delivered by a
// ControlTransport. Method is the protocol method name (for example
// "notifications/action.result"); Params is the raw JSON params value and is
// never included in errors or logs by this package.
type Notification struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// ControlTransport is the minimal transport-agnostic boundary used by
// AgentRuntimeAdapter.
//
// Call invokes one request/response RPC method with params and decodes the
// JSON result into out. out may be a *json.RawMessage (this adapter uses that
// form) or any pointer accepted by the transport's JSON decoder. A transport
// error may implement ErrorCode() string or Code() string to surface the
// runtime's stable protocol code; the server code "images/unavailable" is
// recognized either by such an interface or by appearing in the error text.
//
// SubscribeNotifications returns a channel of runtime notifications. The
// channel may be closed by the transport when the session ends; callers must
// cancel ctx to release the subscription. The adapter starts one subscription
// per adapter instance and fans notifications out to event subscribers and
// internal action waiters.
type ControlTransport interface {
	Call(ctx context.Context, method string, params any, out any) error
	SubscribeNotifications(ctx context.Context) (<-chan Notification, error)
}
