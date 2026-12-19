// Package input contains pure-Go policy and state for the Windows realtime
// physical-input takeover layer described in
// docs/design-docs/skydive-realtime/04-input-takeover.md.
//
// It intentionally performs no OS input, hooks, Raw Input, UI, or IPC work:
//
//   - HeldInputRegistry / HeldLease track logical ownership, TTLs and release
//     ordering of held keys, mouse buttons, modifiers and drags.
//   - Controller implements the Core-side takeover/stop/pause/resume state
//     machine, pending-consent invalidation, action cancellation hooks and
//     media pause policy.
//   - Classifier is a pure InputClassifier for physical activity, local/trusted
//     injection filtering, conservative external-injection handling, movement
//     thresholds and double-Esc stop detection.
//   - HotkeyManager tracks stop hotkey, double-Esc, stop pill and takeover.*
//     capability/limitation reporting.
//
// All timestamps are caller-supplied monotonic microsecond values so behavior
// is deterministic and testable with a fake clock. No method in this package
// calls SendInput, installs hooks, captures the screen or talks to a helper.
package input
