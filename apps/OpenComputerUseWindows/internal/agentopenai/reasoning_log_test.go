package agentopenai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func reasoningFinishChunks(t *testing.T) []string {
	t.Helper()
	return []string{
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
			"reasoning_content": "FIRST thinking api_key=abcd1234 check sk-othersecret99 then click",
		}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
			"reasoning_content": "SECOND thinking with credential sk-test-secret-123",
		}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
			"reasoning_details": []any{
				map[string]any{"type": "reasoning.encrypted", "data": "ENCRYPTED_OPAQUE_SHOULD_NOT_LOG"},
				map[string]any{"type": "reasoning.text", "text": "PLAINTEXT_DETAIL_SHOULD_NOT_LOG"},
			},
		}}}}),
		mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
			"tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": "finish", "arguments": `{"finalAnswer":"done"}`},
			}},
		}}}}),
	}
}

func TestReasoningContentLogWritesActualRedactedChunksOnlyWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "daily-reasoning.log")
	server := newSSEPhaseServer(t, reasoningFinishChunks(t))
	defer server.Close()

	prov, err := New(Config{
		Endpoint:         server.URL,
		SessionID:        "reasoning-log",
		ReasoningLogPath: logPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := agentbackend.ProviderRequest{
		Input:      "PROMPT_SHOULD_NOT_BE_LOGGED",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
	}
	for step := 0; step < 2; step++ {
		turn, err := prov.Generate(context.Background(), req)
		if err != nil {
			t.Fatalf("Generate step %d: %v", step, err)
		}
		if turn.FinalAnswer != "done" {
			t.Fatalf("step %d final answer = %q", step, turn.FinalAnswer)
		}
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read reasoning log: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		"FIRST thinking",
		"SECOND thinking",
		"[REDACTED]",
		"=== reasoning_content step",
		"SENSITIVE local debug log",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("reasoning log missing %q:\n%s", want, text)
		}
	}
	if got := strings.Count(text, "=== reasoning_content step"); got != 2 {
		t.Fatalf("step boundary count = %d, want 2:\n%s", got, text)
	}
	for _, forbidden := range []string{
		"sk-test-secret-123",
		"sk-othersecret99",
		"abcd1234",
		"ENCRYPTED_OPAQUE_SHOULD_NOT_LOG",
		"PLAINTEXT_DETAIL_SHOULD_NOT_LOG",
		"PROMPT_SHOULD_NOT_BE_LOGGED",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("reasoning log leaked %q:\n%s", forbidden, text)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "daily-host.log")); !os.IsNotExist(err) {
		t.Fatalf("reasoning log must use its own sidecar file, daily-host.log exists or stat failed: %v", err)
	}
}

func TestReasoningContentLogOffOrReasoningDisabledWritesNothing(t *testing.T) {
	server := newSSEPhaseServer(t, reasoningFinishChunks(t))
	defer server.Close()

	t.Run("option off", func(t *testing.T) {
		dir := t.TempDir()
		prov, err := New(Config{Endpoint: server.URL, SessionID: "off"})
		if err != nil {
			t.Fatal(err)
		}
		turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
			Input:      "finish",
			Model:      DefaultModel,
			Credential: agentbackend.Secret("sk-test-secret-123"),
		})
		if err != nil || turn.FinalAnswer != "done" {
			t.Fatalf("Generate = %+v, err=%v", turn, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("disabled reasoning log wrote files: %v", entries)
		}
	})

	t.Run("reasoning effort none", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "daily-reasoning.log")
		prov, err := New(Config{
			Endpoint:         server.URL,
			SessionID:        "none",
			ReasoningEffort:  "none",
			ReasoningLogPath: logPath,
		})
		if err != nil {
			t.Fatal(err)
		}
		turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
			Input:      "finish",
			Model:      DefaultModel,
			Credential: agentbackend.Secret("sk-test-secret-123"),
		})
		if err != nil || turn.FinalAnswer != "done" {
			t.Fatalf("Generate = %+v, err=%v", turn, err)
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			t.Fatalf("reasoning_effort=none must not write the sidecar log: %v", err)
		}
	})

	t.Run("reasoning_details only", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "daily-reasoning.log")
		detailsServer := newSSEPhaseServer(t, []string{
			mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"reasoning_details": []any{map[string]any{"type": "reasoning.encrypted", "data": "ENCRYPTED_ONLY"}},
			}}}}),
			mustJSON(t, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
				"tool_calls": []any{map[string]any{
					"index": 0, "id": "call_1", "type": "function",
					"function": map[string]any{"name": "finish", "arguments": `{"finalAnswer":"done"}`},
				}},
			}}}}),
		})
		defer detailsServer.Close()
		prov, err := New(Config{Endpoint: detailsServer.URL, SessionID: "details", ReasoningLogPath: logPath})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
			Input:      "finish",
			Model:      DefaultModel,
			Credential: agentbackend.Secret("sk-test-secret-123"),
		}); err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			raw, _ := os.ReadFile(logPath)
			t.Fatalf("reasoning_details must never be written, got %q", raw)
		}
	})

	t.Run("file error is best effort", func(t *testing.T) {
		dir := t.TempDir()
		prov, err := New(Config{Endpoint: server.URL, SessionID: "ioerr", ReasoningLogPath: dir})
		if err != nil {
			t.Fatal(err)
		}
		turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
			Input:      "finish",
			Model:      DefaultModel,
			Credential: agentbackend.Secret("sk-test-secret-123"),
		})
		if err != nil || turn.FinalAnswer != "done" {
			t.Fatalf("file error must not affect Generate: turn=%+v err=%v", turn, err)
		}
	})
}

func TestReasoningContentLogBoundsAndRotation(t *testing.T) {
	t.Run("per chunk and per request caps", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "daily-reasoning.log")
		l := newReasoningLog(logPath)
		if l == nil {
			t.Fatal("expected logger")
		}
		fixed := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		l.now = func() time.Time { return fixed }
		l.BeginStep("sk-secret-value-123")
		l.WriteDelta(strings.Repeat("q", maxReasoningLogChunkBytes*3))
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(raw), "q"); got != maxReasoningLogChunkBytes {
			t.Fatalf("chunk cap logged %d bytes, want %d", got, maxReasoningLogChunkBytes)
		}
		for i := 0; i < 40; i++ {
			l.WriteDelta(strings.Repeat("j", maxReasoningLogChunkBytes))
		}
		raw, err = os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if got := strings.Count(text, "j"); got != maxReasoningLogRequestBytes-maxReasoningLogChunkBytes {
			t.Fatalf("request cap logged %d j-bytes, want %d", got, maxReasoningLogRequestBytes-maxReasoningLogChunkBytes)
		}
		if !strings.Contains(text, "truncated at 262144 bytes") {
			t.Fatalf("expected truncation marker in log:\n%s", text)
		}
		if !strings.Contains(text, "[2026-12-23T12:00:00Z]") {
			t.Fatalf("expected timestamp prefix in log:\n%s", text)
		}
	})

	t.Run("file cap resets sidecar", func(t *testing.T) {
		logPath := filepath.Join(t.TempDir(), "daily-reasoning.log")
		if err := os.WriteFile(logPath, []byte(strings.Repeat("x", maxReasoningLogFileBytes-8)), 0o600); err != nil {
			t.Fatal(err)
		}
		l := newReasoningLog(logPath)
		l.BeginStep("")
		l.WriteDelta("after rotation")
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if !strings.Contains(text, "log reset at") || !strings.Contains(text, "after rotation") {
			t.Fatalf("expected reset marker and new chunk, got %q", text)
		}
		if strings.Contains(text, "xxxxxxxx") {
			t.Fatalf("old content must be truncated at file cap")
		}
		if len(raw) >= maxReasoningLogFileBytes {
			t.Fatalf("rotated log size = %d, want < %d", len(raw), maxReasoningLogFileBytes)
		}
	})
}
