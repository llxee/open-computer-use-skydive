package runtimecmd

import (
	"context"
	"encoding/json"
	"errors"
)

// PSEngineFunc executes one JSON operation against the packaged PowerShell
// Windows runtime and returns the raw JSON response document. It is registered
// by package main (which owns the embedded runtime.ps1) so the realtime
// control plane can resolve windows and dispatch actions without duplicating
// the legacy bridge.
type PSEngineFunc func(ctx context.Context, request map[string]any) (json.RawMessage, error)

var psEngine PSEngineFunc

// ErrPSEngineUnavailable reports that no PowerShell engine was registered in
// this process. It maps to media/helper unavailable style errors at callers.
var ErrPSEngineUnavailable = errors.New("runtimecmd: PowerShell engine is not registered")

// RegisterPSEngine installs the process-wide PowerShell bridge callback.
func RegisterPSEngine(fn PSEngineFunc) {
	psEngine = fn
}

func runPSEngine(ctx context.Context, request map[string]any) (json.RawMessage, error) {
	if psEngine == nil {
		return nil, ErrPSEngineUnavailable
	}
	return psEngine(ctx, request)
}
