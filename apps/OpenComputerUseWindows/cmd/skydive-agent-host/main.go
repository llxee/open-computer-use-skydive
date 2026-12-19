// Command skydive-agent-host is a trust-side controller host for real-model
// testing of the Skydive runtime. It connects to the runtime controller named
// pipe, negotiates protocol v0.2, starts a primaryMonitor capture session
// (which requires the Electron UI consent dialog), and runs the agent backend
// loop with an OpenAI-compatible model provider against the live fixture.
//
// It prints only fixed, non-sensitive EVENT lines and writes the turn result to
// an explicit local result file. Endpoint tokens, model credentials, raw
// observations, action contents and provider payloads are never printed.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentopenai"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/runtimeadapters"
)

type hostResult struct {
	OK           bool                      `json:"ok"`
	Provider     string                    `json:"provider"`
	Model        string                    `json:"model"`
	SpecVersion  string                    `json:"specVersion"`
	Reasoning    string                    `json:"reasoningEffort,omitempty"`
	FinalAnswer  string                    `json:"finalAnswer,omitempty"`
	ErrorCode    string                    `json:"errorCode,omitempty"`
	ErrorMessage string                    `json:"errorMessage,omitempty"`
	State        string                    `json:"state,omitempty"`
	TurnStatus   string                    `json:"turnStatus,omitempty"`
	Usage        agentbackend.Usage        `json:"usage"`
	Metrics      *agentbackend.TurnMetrics `json:"metrics,omitempty"`
	RuntimeState *runtimeSnapshotResult    `json:"runtimeState,omitempty"`
}

type runtimeSnapshotResult struct {
	RuntimePID       int                   `json:"runtimePid"`
	Version          string                `json:"version,omitempty"`
	ProtocolVersion  string                `json:"protocolVersion,omitempty"`
	ActiveConnection string                `json:"activeConnectionId,omitempty"`
	Session          *runtimeSessionResult `json:"session,omitempty"`
}

type runtimeSessionResult struct {
	SessionID string `json:"sessionId"`
	Epoch     int64  `json:"epoch"`
	Phase     string `json:"phase"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	ServerInfo      map[string]any `json:"serverInfo"`
	Capabilities    map[string]any `json:"capabilities"`
}

type sessionStartResult struct {
	SessionID string `json:"sessionId"`
	Epoch     int64  `json:"epoch"`
	Phase     string `json:"phase"`
}

func main() {
	os.Exit(run())
}

func run() int {
	var (
		endpointPath  = flag.String("endpoint-path", "", "runtime endpoint.json path (default %LOCALAPPDATA%\\OpenComputerUse\\runtime\\endpoint.json)")
		windowID      = flag.Int64("window-id", 0, "optional top-level window handle for observe")
		maxElements   = flag.Int("max-elements", 0, "optional observe maxElements (1..1000)")
		modelName     = flag.String("model", agentopenai.DefaultModel, "model identifier")
		providerName  = flag.String("provider", "opencode-go", "logical provider name for status")
		apiEndpoint   = flag.String("api-endpoint", agentopenai.DefaultEndpoint, "OpenAI-compatible API base URL")
		reasoning     = flag.String("reasoning-effort", "", "optional provider reasoning effort: none, low, high, max")
		credentialEnv = flag.String("credential-env", "OCU_MODEL_API_KEY", "environment variable holding the model API key")
		task          = flag.String("task", "", "user task for the agent backend")
		instructions  = flag.String("instructions", "", "optional trusted task instructions")
		maxSteps      = flag.Int("max-steps", 10, "maximum backend steps")
		resultFile    = flag.String("result-file", "", "local JSON result output path (never committed)")
		timeout       = flag.Duration("timeout", 180*time.Second, "overall agent run timeout")
	)
	flag.Parse()
	if strings.TrimSpace(*task) == "" {
		fmt.Fprintln(os.Stderr, "host: --task is required")
		return 2
	}
	if *maxSteps <= 0 {
		fmt.Fprintln(os.Stderr, "host: --max-steps must be positive")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	result := hostResult{Provider: strings.TrimSpace(*providerName), Model: strings.TrimSpace(*modelName), Reasoning: strings.ToLower(strings.TrimSpace(*reasoning))}
	writeResult := func(res hostResult) {
		if strings.TrimSpace(*resultFile) == "" {
			return
		}
		b, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "host: encode result failed")
			return
		}
		if err := os.WriteFile(*resultFile, append(b, '\n'), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "host: write result failed")
		}
	}

	fail := func(code string, message string) int {
		result.ErrorCode = code
		result.ErrorMessage = safeText(message, 400)
		writeResult(result)
		emit("error code=%s", safeText(code, 80))
		if result.ErrorMessage != "" {
			fmt.Fprintln(os.Stderr, "host error:", result.ErrorMessage)
		}
		return 1
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	transport, err := runtimeadapters.DialWindowsPipe(dialCtx, runtimeadapters.WindowsPipeOptions{
		EndpointPath:    *endpointPath,
		Role:            "controller",
		ClientName:      "skydive-agent-host",
		ProtocolVersion: runtimeadapters.DefaultPipeProtocolVersion,
		RequestTimeout:  120 * time.Second,
	})
	dialCancel()
	if err != nil {
		return fail("runtime/connect_failed", err.Error())
	}
	defer transport.Close()
	emit("connected runtimePid=%d", transport.RuntimePid())

	initParams := map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"experimental": map[string]any{
				"io.opencomputeruse/realtime/v1": map[string]any{"specVersion": "0.2"},
			},
		},
		"clientInfo": map[string]any{"name": "skydive-agent-host", "version": "1.0.0"},
	}
	var initRes initializeResult
	if err := transport.Call(ctx, "initialize", initParams, &initRes); err != nil {
		return fail("runtime/initialize_failed", err.Error())
	}
	if strings.TrimSpace(initRes.ProtocolVersion) == "" {
		return fail("runtime/initialize_failed", "initialize response missing protocolVersion")
	}
	result.SpecVersion = "0.2"
	emit("initialized protocol=%s spec=0.2", safeText(initRes.ProtocolVersion, 32))

	sessionCommand := "host-session-start-" + randomHex(8)
	var startRes sessionStartResult
	if err := transport.Call(ctx, "session.start", map[string]any{"commandId": sessionCommand}, &startRes); err != nil {
		return fail("runtime/session_start_failed", err.Error())
	}
	if strings.TrimSpace(startRes.SessionID) == "" {
		return fail("runtime/session_start_failed", "session.start response missing sessionId")
	}
	emit("session_started")

	mediaCommand := "host-media-start-" + randomHex(8)
	var mediaRes json.RawMessage
	if err := transport.Call(ctx, "media.start", map[string]any{
		"commandId": mediaCommand,
		"scope":     map[string]any{"kind": "primaryMonitor"},
	}, &mediaRes); err != nil {
		stopSession(transport)
		return fail("runtime/media_start_failed", err.Error())
	}
	emit("media_started")

	adapter, err := runtimeadapters.NewAgentRuntimeAdapter(transport, runtimeadapters.AgentRuntimeOptions{
		StreamPrefix: "skydive",
		WindowID:     *windowID,
		MaxElements:  *maxElements,
	})
	if err != nil {
		stopSession(transport)
		return fail("host/adapter_failed", err.Error())
	}
	provider, err := agentopenai.New(agentopenai.Config{
		Endpoint:        *apiEndpoint,
		Model:           *modelName,
		ReasoningEffort: *reasoning,
	})
	if err != nil {
		stopSession(transport)
		return fail("host/provider_failed", err.Error())
	}

	turnResults := make(chan agentbackend.TurnResult, 4)
	backend, err := agentbackend.New(ctx, agentbackend.Options{
		Model: agentbackend.ModelConfig{
			Provider:      *providerName,
			Model:         *modelName,
			DisplayName:   "DeepSeek V4.1 Flash",
			Endpoint:      *apiEndpoint,
			CredentialEnv: *credentialEnv,
		},
		Provider:     provider,
		Adapter:      adapter,
		MaxSteps:     *maxSteps,
		SystemPrompt: *instructions,
		OnTurnResult: func(r agentbackend.TurnResult) {
			select {
			case turnResults <- r:
			default:
			}
		},
	})
	if err != nil {
		stopSession(transport)
		return fail("host/backend_failed", err.Error())
	}
	defer adapter.Close()

	statusCh, unsubscribe := backend.Subscribe()
	statusDone := make(chan struct{})
	go func() {
		defer close(statusDone)
		last := ""
		for ev := range statusCh {
			state := string(ev.Snapshot.State)
			if state == last {
				continue
			}
			last = state
			emit("state=%s", safeText(state, 32))
		}
	}()

	if err := backend.SubmitInput(ctx, *task); err != nil {
		_ = backend.Close(context.Background())
		unsubscribe()
		<-statusDone
		stopSession(transport)
		return fail("host/submit_failed", err.Error())
	}
	emit("submitted")

	var turn agentbackend.TurnResult
	gotTurn := false
	select {
	case turn = <-turnResults:
		gotTurn = true
	case <-ctx.Done():
		cancelCtx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		_ = backend.Cancel(cancelCtx)
		cancelFn()
	}
	if !gotTurn {
		select {
		case turn = <-turnResults:
			gotTurn = true
		case <-time.After(3 * time.Second):
		}
	}

	closeCtx, closeCancel := context.WithTimeout(context.Background(), 8*time.Second)
	_ = backend.Close(closeCtx)
	closeCancel()
	unsubscribe()
	select {
	case <-statusDone:
	case <-time.After(2 * time.Second):
	}

	st := backend.Status()
	result.State = string(st.State)
	result.TurnStatus = string(st.TurnStatus)
	result.Usage = st.Usage
	if gotTurn && turn.Metrics != nil {
		result.Metrics = turn.Metrics
		emitMetrics(turn.Metrics)
	}
	if st.LastError != nil {
		result.ErrorCode = st.LastError.Code
		result.ErrorMessage = st.LastError.Message
	}
	var runtimeState runtimeSnapshotResult
	stateCtx, stateCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := transport.Call(stateCtx, "runtime.state", map[string]any{}, &runtimeState); err == nil {
		result.RuntimeState = &runtimeState
	}
	stateCancel()
	stopSession(transport)
	if gotTurn {
		switch turn.Status {
		case agentbackend.TurnStatusCompleted:
			result.OK = true
			result.FinalAnswer = turn.FinalAnswer
			result.ErrorCode = ""
			result.ErrorMessage = ""
			emit("turn_completed")
			writeResult(result)
			return 0
		case agentbackend.TurnStatusFailed:
			if turn.Error != nil {
				result.ErrorCode = string(turn.Error.Code)
				result.ErrorMessage = turn.Error.Message
			}
			writeResult(result)
			emit("turn_failed code=%s", safeText(result.ErrorCode, 80))
			return 1
		default:
			result.ErrorCode = "host/turn_not_completed"
			result.ErrorMessage = "turn ended without completion"
			writeResult(result)
			emit("turn_ended status=%s", safeText(string(turn.Status), 32))
			return 1
		}
	}
	if ctx.Err() != nil {
		result.ErrorCode = "host/timeout_or_cancelled"
		result.ErrorMessage = "agent turn did not complete before timeout/cancel"
	} else if result.ErrorCode == "" {
		result.ErrorCode = "host/no_turn_result"
		result.ErrorMessage = "agent turn produced no result"
	}
	writeResult(result)
	emit("turn_failed code=%s", safeText(result.ErrorCode, 80))
	return 1
}

func stopSession(transport *runtimeadapters.WindowsPipeTransport) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var ignored json.RawMessage
	_ = transport.Call(ctx, "media.stop", map[string]any{"commandId": "host-media-stop-" + randomHex(8)}, &ignored)
	_ = transport.Call(ctx, "session.stop", map[string]any{"commandId": "host-session-stop-" + randomHex(8)}, &ignored)
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func emit(format string, args ...any) {
	fmt.Printf("EVENT "+format+"\n", args...)
}

func emitMetrics(m *agentbackend.TurnMetrics) {
	if m == nil {
		return
	}
	for _, step := range m.ProviderSteps {
		emit("provider_step step=%d kind=%s streamed=%t ttft_ms=%.3f first_content_ms=%.3f headers_ms=%.3f total_ms=%.3f tokens_in=%d tokens_out=%d",
			step.Step, safeText(step.Kind, 32), step.Streamed, step.TTFTMs, step.FirstContentMs, step.HeadersMs, step.TotalMs, step.InputTokens, step.OutputTokens)
	}
	for _, action := range m.Actions {
		emit("action_latency step=%d type=%s status=%s delivery=%s submit_ms=%.3f consent_required=%t consent_wait_ms=%.3f total_ms=%.3f",
			action.Step, safeText(action.Type, 32), safeText(action.Status, 32), safeText(action.Delivery, 32),
			action.SubmitMs, action.ConsentRequired, action.ConsentWaitMs, action.TotalMs)
	}
	emit("turn_metrics turn_ms=%.3f observations=%d observation_total_ms=%.3f image_requests=%d image_total_ms=%.3f action_total_ms=%.3f consent_wait_total_ms=%.3f",
		m.TurnDurationMs, m.Observations, m.ObservationTotalMs, m.ImageRequests, m.ImageTotalMs, m.ActionTotalMs, m.ConsentWaitTotalMs)
}

func safeText(s string, max int) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			r = ' '
		}
		if r == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out
}
