// Package runtimeadapters wires the existing pure-Go domain packages into
// runtime-facing adapters. It is transport-free at its core: callers provide a
// ControlTransport (for example a JSON-RPC or WebSocket implementation) and an
// optional localstate.Store implementation.
//
// Nothing in this package launches Electron, helpers, the runtime process,
// desktop automation or media capture. Tests exercise the adapters with fake
// transports and temporary-directory FileStore instances only.
//
// # What is adapted
//
//   - AgentRuntimeAdapter implements agentbackend.RuntimeAdapter on top of a
//     ControlTransport: observe, images.pull (direct base64 frames and chunked
//     manifest transfers), streaming action submission via
//     actions.append/actions.finish, actions.cancel, and translation of
//     notifications into agentbackend.RuntimeEvent values.
//   - LocalStateRecorder writes sanitized session/action/consent records to a
//     localstate.Store and maps localstate recovery results to a concise
//     summary. It never stores raw action text, typed values, secrets, nonces,
//     or media.
//
// # Protocol notes and limitations
//
// The frozen runtime v0.1 protocol exposes actions.append/finish/cancel and
// notifications, but no separate image transfer RPC. Additive v0.2 images.pull
// accepts direct base64 frames, inline manifest+chunks, or a bounded manifest
// plus resource descriptor whose chunks are fetched with images.chunk.
// Base64/chunk payload sizes are bounded locally before decoding.
//
// Notifications that have no direct agentbackend equivalent (session.state,
// action.accepted, consent.required) are surfaced with package-defined
// RuntimeEventKind values. The agent backend ignores unknown kinds; providers
// that care can inspect them directly.
package runtimeadapters
