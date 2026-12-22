package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/realtimelink"
)

func TestValidateRealtimeFlags(t *testing.T) {
	cases := []struct {
		name        string
		interactive bool
		provider    string
		audio       bool
		want        string
		wantErr     bool
	}{
		{name: "text mode defaults", interactive: false, provider: "", audio: false, want: ""},
		{name: "audio without provider", interactive: false, provider: "", audio: true, wantErr: true},
		{name: "interactive audio without provider", interactive: true, provider: "", audio: true, wantErr: true},
		{name: "moss interactive", interactive: true, provider: "moss-live", audio: false, want: "moss-live"},
		{name: "gemini trimmed case audio", interactive: true, provider: " Gemini ", audio: true, want: "gemini"},
		{name: "provider requires interactive", interactive: false, provider: "moss-live", audio: false, wantErr: true},
		{name: "unsupported provider", interactive: true, provider: "openai", audio: false, wantErr: true},
		{name: "alias rejected", interactive: true, provider: "moss", audio: false, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateRealtimeFlags(tc.interactive, tc.provider, tc.audio)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("validateRealtimeFlags(%t, %q, %t) = %q, nil; want error", tc.interactive, tc.provider, tc.audio, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateRealtimeFlags(%t, %q, %t) error = %v", tc.interactive, tc.provider, tc.audio, err)
			}
			if got != tc.want {
				t.Fatalf("validateRealtimeFlags(%t, %q, %t) = %q, want %q", tc.interactive, tc.provider, tc.audio, got, tc.want)
			}
		})
	}
}

func TestRealtimeResolvedModelDefaults(t *testing.T) {
	if got := realtimeResolvedModel("moss-live", ""); got != "moss-live-1.1" {
		t.Fatalf("moss default model = %q", got)
	}
	if got := realtimeResolvedModel("gemini", ""); got != "gemini-live-1" {
		t.Fatalf("gemini default model = %q", got)
	}
	if got := realtimeResolvedModel("gemini", " custom-model "); got != "custom-model" {
		t.Fatalf("explicit model = %q", got)
	}
}

func TestRealtimeCapabilitiesLineFormatting(t *testing.T) {
	caps := realtimelink.RealtimeCapabilities{
		Status:      realtimelink.StatusDegraded,
		Reason:      "audio_pipeline_not_implemented",
		AudioInput:  true,
		AudioOutput: true,
	}
	line := newRealtimeCapabilitiesLine("gemini", "gemini-live-1", caps)
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.ContainsAny(string(raw), "\n\r") {
		t.Fatalf("realtime capabilities JSON is not single-line: %q", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["textInput"] != true || decoded["audioInput"] != true || decoded["audioOutput"] != true ||
		decoded["transport"] != "realtime" || decoded["provider"] != "gemini" ||
		decoded["model"] != "gemini-live-1" || decoded["realtime"] != true ||
		decoded["status"] != realtimelink.StatusDegraded ||
		decoded["reason"] != "audio_pipeline_not_implemented" {
		t.Fatalf("realtime capabilities JSON = %#v", decoded)
	}

	noAudio := newRealtimeCapabilitiesLine("moss-live", "moss-live-1.1", realtimelink.RealtimeCapabilities{
		Status: realtimelink.StatusDegraded,
		Reason: "audio_unavailable",
	})
	noAudioRaw, err := json.Marshal(noAudio)
	if err != nil {
		t.Fatalf("json.Marshal no-audio: %v", err)
	}
	var decodedNoAudio map[string]any
	if err := json.Unmarshal(noAudioRaw, &decodedNoAudio); err != nil {
		t.Fatalf("json.Unmarshal no-audio: %v", err)
	}
	if decodedNoAudio["audioInput"] != false || decodedNoAudio["audioOutput"] != false ||
		decodedNoAudio["status"] != realtimelink.StatusDegraded || decodedNoAudio["reason"] != "audio_unavailable" {
		t.Fatalf("no-audio realtime capabilities JSON = %#v", decodedNoAudio)
	}
}

func TestRealtimeEventLineSanitizesAndOmitsArgs(t *testing.T) {
	ev := realtimelink.RealtimeEvent{
		Kind:      "tool.call\nnow",
		CallID:    "call-1",
		Name:      "ocu_run_task",
		Text:      strings.Repeat("a", realtimeEventTextMax+50),
		Args:      json.RawMessage(`{"objective":"top-secret"}`),
		Mode:      realtimelink.ToolModeAsyncEffect,
		ReadOnly:  true,
		ErrorCode: "realtime/none",
		Usage:     &realtimelink.RealtimeUsage{InputTokens: 12, OutputTokens: 4},
	}
	line := newRealtimeEventLine(ev)
	if line.Kind != "tool.call now" {
		t.Fatalf("sanitized kind = %q", line.Kind)
	}
	if len(line.Text) != realtimeEventTextMax {
		t.Fatalf("sanitized text length = %d, want %d", len(line.Text), realtimeEventTextMax)
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.ContainsAny(string(raw), "\n\r") {
		t.Fatalf("realtime event JSON is not single-line: %q", raw)
	}
	if strings.Contains(string(raw), "top-secret") || strings.Contains(string(raw), "objective") || strings.Contains(string(raw), "args") {
		t.Fatalf("realtime event leaked raw args: %s", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["callId"] != "call-1" || decoded["name"] != "ocu_run_task" ||
		decoded["mode"] != realtimelink.ToolModeAsyncEffect || decoded["readOnly"] != true ||
		decoded["errorCode"] != "realtime/none" {
		t.Fatalf("realtime event JSON = %#v", decoded)
	}
	usage, ok := decoded["usage"].(map[string]any)
	if !ok || usage["inputTokens"] != float64(12) || usage["outputTokens"] != float64(4) {
		t.Fatalf("realtime event usage = %#v", decoded["usage"])
	}

	noUsageRaw, err := json.Marshal(newRealtimeEventLine(realtimelink.RealtimeEvent{Kind: realtimelink.EventAssistantText}))
	if err != nil {
		t.Fatalf("json.Marshal no-usage: %v", err)
	}
	var noUsage map[string]any
	if err := json.Unmarshal(noUsageRaw, &noUsage); err != nil {
		t.Fatalf("json.Unmarshal no-usage: %v", err)
	}
	if _, exists := noUsage["usage"]; exists {
		t.Fatalf("nil usage should be omitted: %s", noUsageRaw)
	}
	if _, exists := noUsage["args"]; exists {
		t.Fatalf("args should always be omitted: %s", noUsageRaw)
	}
}

func TestRealtimeAudioLineFormatting(t *testing.T) {
	chunk := realtimelink.RealtimeAudioChunk{
		RunID:        "run-1",
		TurnID:       "turn-1",
		ChunkID:      "chunk-1",
		SampleRateHz: 48000,
		Channels:     1,
		Format:       "",
		DurationMs:   20,
		Data:         []byte{1, 2, 3, 4},
	}
	line := newRealtimeAudioLine(chunk)
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.ContainsAny(string(raw), "\n\r") {
		t.Fatalf("audio JSON is not single-line: %q", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["dataBase64"] != base64.StdEncoding.EncodeToString(chunk.Data) ||
		decoded["sampleRateHz"] != float64(48000) || decoded["channels"] != float64(1) ||
		decoded["format"] != realtimelink.AudioFormatPCM16 ||
		decoded["runId"] != "run-1" || decoded["turnId"] != "turn-1" ||
		decoded["chunkId"] != "chunk-1" || decoded["durationMs"] != float64(20) {
		t.Fatalf("audio JSON = %#v", decoded)
	}

	stop := realtimelink.RealtimeAudioStop{RunID: "run-1", TurnID: "turn-1", Reason: "interrupted"}
	stopLine := newRealtimeAudioStopLine(stop)
	stopRaw, err := json.Marshal(stopLine)
	if err != nil {
		t.Fatalf("json.Marshal stop: %v", err)
	}
	var decodedStop map[string]any
	if err := json.Unmarshal(stopRaw, &decodedStop); err != nil {
		t.Fatalf("json.Unmarshal stop: %v", err)
	}
	if decodedStop["runId"] != "run-1" || decodedStop["turnId"] != "turn-1" || decodedStop["reason"] != "interrupted" {
		t.Fatalf("audio stop JSON = %#v", decodedStop)
	}
}

func TestParseRealtimeAudioCommand(t *testing.T) {
	validData := []byte{1, 2, 3, 4}
	got, code, message := parseRealtimeAudioCommand(stdinCommand{PCMBase64: base64.StdEncoding.EncodeToString(validData)})
	if code != "" || message != "" {
		t.Fatalf("valid audio rejected: code=%q message=%q", code, message)
	}
	if string(got) != string(validData) {
		t.Fatalf("decoded audio = %v, want %v", got, validData)
	}

	maxData := make([]byte, maxRealtimeAudioDecodedBytes)
	got, code, message = parseRealtimeAudioCommand(stdinCommand{PCMBase64: base64.StdEncoding.EncodeToString(maxData)})
	if code != "" || len(got) != maxRealtimeAudioDecodedBytes {
		t.Fatalf("max audio frame rejected: code=%q message=%q len=%d", code, message, len(got))
	}

	tooBig := make([]byte, maxRealtimeAudioDecodedBytes+1)
	_, code, message = parseRealtimeAudioCommand(stdinCommand{PCMBase64: base64.StdEncoding.EncodeToString(tooBig)})
	if code != "host/invalid_input" || message == "" {
		t.Fatalf("oversized audio = code %q message %q, want host/invalid_input", code, message)
	}

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "whitespace", raw: "   "},
		{name: "invalid base64", raw: "not-base64!!!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, code, message := parseRealtimeAudioCommand(stdinCommand{PCMBase64: tc.raw})
			if code != "host/invalid_input" || message == "" || data != nil {
				t.Fatalf("parseRealtimeAudioCommand(%q) = (%v, %q, %q)", tc.raw, data, code, message)
			}
		})
	}
}

func TestParseRealtimePlaybackCommand(t *testing.T) {
	cases := []struct {
		name      string
		cmd       stdinCommand
		want      realtimePlaybackCommand
		wantError bool
	}{
		{
			name: "chunk",
			cmd:  stdinCommand{Kind: "chunk", RunID: " run-1 ", TurnID: "turn-1", ChunkID: "chunk-1"},
			want: realtimePlaybackCommand{Kind: "chunk", RunID: "run-1", TurnID: "turn-1", ChunkID: "chunk-1"},
		},
		{
			name: "completed case-insensitive",
			cmd:  stdinCommand{Kind: " Completed ", RunID: "run-1", TurnID: "turn-1"},
			want: realtimePlaybackCommand{Kind: "completed", RunID: "run-1", TurnID: "turn-1"},
		},
		{
			name: "stopped",
			cmd:  stdinCommand{Kind: "stopped", RunID: "run-1", TurnID: "turn-1", PlayedAudioMs: 1500},
			want: realtimePlaybackCommand{Kind: "stopped", RunID: "run-1", TurnID: "turn-1", PlayedAudioMs: 1500},
		},
		{name: "unknown kind", cmd: stdinCommand{Kind: "paused", RunID: "run-1", TurnID: "turn-1"}, wantError: true},
		{name: "chunk missing chunkId", cmd: stdinCommand{Kind: "chunk", RunID: "run-1", TurnID: "turn-1"}, wantError: true},
		{name: "completed missing runId", cmd: stdinCommand{Kind: "completed", TurnID: "turn-1"}, wantError: true},
		{name: "stopped missing turnId", cmd: stdinCommand{Kind: "stopped", RunID: "run-1"}, wantError: true},
		{name: "stopped negative played", cmd: stdinCommand{Kind: "stopped", RunID: "run-1", TurnID: "turn-1", PlayedAudioMs: -1}, wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, code, message := parseRealtimePlaybackCommand(tc.cmd)
			if tc.wantError {
				if code != "host/invalid_input" || message == "" {
					t.Fatalf("parseRealtimePlaybackCommand(%+v) = (%+v, %q, %q), want host/invalid_input", tc.cmd, got, code, message)
				}
				return
			}
			if code != "" || message != "" {
				t.Fatalf("parseRealtimePlaybackCommand(%+v) = (%+v, %q, %q), want valid", tc.cmd, got, code, message)
			}
			if got != tc.want {
				t.Fatalf("parseRealtimePlaybackCommand(%+v) = %+v, want %+v", tc.cmd, got, tc.want)
			}
		})
	}
}

func TestEmitRealtimeLinesUseEmitWriter(t *testing.T) {
	output := captureEmitOutput(t)
	emitRealtimeCapabilities("moss-live", "moss-live-1.1", realtimelink.RealtimeCapabilities{
		Status:      realtimelink.StatusDegraded,
		Reason:      "audio_unavailable",
		AudioInput:  false,
		AudioOutput: false,
	})
	emitRealtimeEvent(realtimelink.RealtimeEvent{
		Kind: realtimelink.EventToolCall,
		Name: realtimelink.ToolRunTask,
		Args: json.RawMessage(`{"objective":"secret"}`),
	})
	emitRealtimeAudioChunk(realtimelink.RealtimeAudioChunk{
		RunID: "run-1", TurnID: "turn-1", ChunkID: "chunk-1",
		SampleRateHz: 48000, Channels: 1, Format: realtimelink.AudioFormatPCM16,
		Data: []byte{1, 2, 3}, DurationMs: 10,
	})
	emitRealtimeAudioStop(realtimelink.RealtimeAudioStop{RunID: "run-1", TurnID: "turn-1", Reason: "interrupted"})
	got := output()
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("emitted lines = %d, want 4:\n%s", len(lines), got)
	}
	prefixes := []string{"CAPABILITIES {", "REALTIME_EVENT {", "AUDIO {", "AUDIO_STOP {"}
	for i, prefix := range prefixes {
		if !strings.HasPrefix(lines[i], prefix) {
			t.Fatalf("line %d = %q, want prefix %q", i, lines[i], prefix)
		}
	}
	if strings.Contains(got, "secret") || strings.Contains(got, "objective") {
		t.Fatalf("realtime output leaked raw args: %s", got)
	}
}
