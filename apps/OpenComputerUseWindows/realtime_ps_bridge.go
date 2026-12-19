package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	ocurt "github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/runtimecmd"
)

// This file wires the packaged runtime.ps1 bridge into the realtime control
// plane. Legacy MCP/call/snapshot paths keep using runPowerShell untouched.

func init() {
	ocurt.RegisterPSEngine(runPowerShellRealtime)
}

// realtimeProcessEnv strips the legacy global-pointer fallback opt-in so a
// realtime PowerShell child can never inherit it from the outer process.
func realtimeProcessEnv() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		name := entry
		if index := strings.IndexByte(entry, '='); index >= 0 {
			name = entry[:index]
		}
		if strings.EqualFold(name, "OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS") {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func runPowerShellRealtime(ctx context.Context, request map[string]any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	tempDir, err := os.MkdirTemp("", "open-computer-use-realtime-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)
	scriptPath := filepath.Join(tempDir, "runtime.ps1")
	operationPath := filepath.Join(tempDir, "operation.json")
	if err := os.WriteFile(scriptPath, []byte(windowsRuntimeScript), 0o600); err != nil {
		return nil, err
	}
	operationData, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(operationPath, operationData, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath, operationPath)
	hideConsoleWindow(cmd)
	cmd.Env = realtimeProcessEnv()
	output, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("Windows runtime timed out after 30s")
	}
	if err != nil {
		text := strings.TrimSpace(string(output))
		if text == "" {
			text = err.Error()
		}
		return nil, fmt.Errorf("Windows runtime failed: %s", text)
	}
	trimmed := strings.TrimSpace(string(output))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return nil, errors.New("Windows runtime returned invalid JSON")
	}
	return json.RawMessage(trimmed), nil
}
