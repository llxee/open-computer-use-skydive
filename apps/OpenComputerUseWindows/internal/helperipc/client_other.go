//go:build !windows

package helperipc

import (
	"context"
	"time"
)

// Options mirrors the Windows Options definition so callers compile
// cross-platform. The helper IPC transport is Windows-only.
type Options struct {
	ExecutablePath     string
	RuntimeVersion     string
	ControlPipe        string
	MediaPipe          string
	SecurityDescriptor string
	RuntimePID         int
	ControlTimeout     time.Duration
	CaptureTimeout     time.Duration

	OnInterrupted  func(params map[string]any)
	OnNotification func(method string, params map[string]any)
	OnSample       func(sample Sample)
	OnImage        func(sample ImageSample)
	OnMediaClosed  func(err error)
}

// Helper is a stub on non-Windows platforms.
type Helper struct{}

func unsupportedPlatformError() *HelperError {
	return newHelperError(CodeHelperUnavailable, "helper IPC is only supported on Windows", false, nil)
}

// Start always returns an unsupported-platform error on non-Windows systems.
func Start(opts Options) (*Helper, error) {
	_ = opts
	return nil, unsupportedPlatformError()
}

func (h *Helper) Alive() bool                    { return false }
func (h *Helper) Capabilities() map[string]any   { return nil }
func (h *Helper) HelperVersion() string          { return "" }
func (h *Helper) PID() int                       { return 0 }
func (h *Helper) Interrupted() bool              { return false }
func (h *Helper) Close()                         {}
func (h *Helper) Wait(ctx context.Context) error { return nil }

func (h *Helper) Call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	return nil, unsupportedPlatformError()
}

func (h *Helper) CapabilitiesGet(ctx context.Context) (map[string]any, error) {
	return nil, unsupportedPlatformError()
}

func (h *Helper) Ping(ctx context.Context, nonce string) error {
	return unsupportedPlatformError()
}

func (h *Helper) CaptureStart(ctx context.Context, scope map[string]any, options map[string]any) (map[string]any, error) {
	return nil, unsupportedPlatformError()
}

func (h *Helper) CaptureStop(ctx context.Context) error {
	return unsupportedPlatformError()
}

func (h *Helper) CaptureConfigure(ctx context.Context, options CaptureConfigureOptions) (map[string]any, error) {
	return nil, unsupportedPlatformError()
}

func (h *Helper) MediaStatus(ctx context.Context) (map[string]any, error) {
	return nil, unsupportedPlatformError()
}

func (h *Helper) Feedback(ctx context.Context, targetBitrateKbps *int, fps *int, requestKeyframe bool) error {
	return unsupportedPlatformError()
}

func (h *Helper) Shutdown(ctx context.Context) error {
	return unsupportedPlatformError()
}
