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
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentopenai"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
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

	ThinkingSummaryPolicy string   `json:"thinkingSummaryPolicy,omitempty"`
	FramePushMode         string   `json:"framePushMode,omitempty"`
	FramePushWindowMs     int      `json:"framePushWindowMs,omitempty"`
	FramePushMaxFrames    int      `json:"framePushMaxFrames,omitempty"`
	Limitations           []string `json:"limitations,omitempty"`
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
		endpointPath          = flag.String("endpoint-path", "", "runtime endpoint.json path (default %LOCALAPPDATA%\\OpenComputerUse\\runtime\\endpoint.json)")
		windowID              = flag.Int64("window-id", 0, "optional top-level window handle for observe; 0 leaves the session unpinned (v0.2 desktop scope / auto window binding)")
		maxElements           = flag.Int("max-elements", 0, "optional observe maxElements (1..1000)")
		modelName             = flag.String("model", agentopenai.DefaultModel, "model identifier")
		providerName          = flag.String("provider", "opencode-go", "logical provider name for status")
		apiEndpoint           = flag.String("api-endpoint", agentopenai.DefaultEndpoint, "OpenAI-compatible API base URL")
		reasoning             = flag.String("reasoning-effort", "", "optional provider reasoning effort: none, low, high, max")
		reasoningLog          = flag.Bool("reasoning-log", false, "write provider-returned reasoning_content chunks to a sensitive local sidecar file under OCU_DAILY_LOG_DIR (opt-in; never logs reasoning_details)")
		maxTokens             = flag.Int("max-tokens", agentopenai.DefaultMaxTokens, "maximum completion tokens per provider step (1..1000000)")
		credentialEnv         = flag.String("credential-env", "OCU_MODEL_API_KEY", "environment variable holding the model API key")
		task                  = flag.String("task", "", "user task for the agent backend")
		instructions          = flag.String("instructions", "", "optional trusted task instructions")
		maxSteps              = flag.Int("max-steps", agentbackend.DefaultMaxSteps, "maximum backend steps (0 = unlimited)")
		turnPolicy            = flag.String("turn-policy", string(agentbackend.TurnPolicyInterrupt), "how user replies are handled during an active turn: interrupt or queue")
		thinkingSummary       = flag.String("thinking-summary", thinkingSummaryAuto, "optional thinking summary policy: auto or off (off keeps only the thinking phase, no summary)")
		framePush             = flag.String("frame-push", string(agentbackend.DefaultFramePushMode), "automatic half-duplex per-step screen frame push: off, latest, or window")
		framePushWindow       = flag.Int("frame-push-window-ms", agentbackend.DefaultFramePushWindowMs, "trailing window in ms for --frame-push window (100..30000)")
		framePushFrames       = flag.Int("frame-push-max-frames", agentbackend.DefaultFramePushMaxFrames, "max frames per push for --frame-push window (1..8)")
		resultFile            = flag.String("result-file", "", "local JSON result output path (never committed)")
		timeout               = flag.Duration("timeout", 180*time.Second, "overall agent run timeout")
		interactive           = flag.Bool("interactive", false, "keep runtime session/media/backend alive and accept JSON line commands on stdin")
		nativeInput           = flag.Bool("native-input", false, "drive the primary display by screenshot coordinates and focused keyboard input (interactive text only)")
		realtimeProvider      = flag.String("realtime-provider", "", "optional interactive realtime foreground provider: moss-live or gemini")
		realtimeModel         = flag.String("realtime-model", "", "optional realtime model id; empty uses provider default")
		realtimeEndpoint      = flag.String("realtime-endpoint", "", "optional realtime WebSocket endpoint override")
		realtimeAudio         = flag.Bool("realtime-audio", false, "enable direct audio input/output for an audio-capable realtime provider")
		realtimeCredentialEnv = flag.String("realtime-credential-env", "OCU_REALTIME_API_KEY", "environment variable holding the realtime provider API key")
		safetyGuards          = flag.Bool("safety-guards", true, "enable safety guards (default true); --safety-guards=false disables ALL safety gates including loop guards and freshness/target checks")
	)
	flag.Parse()
	realtimeProviderName, err := validateRealtimeFlags(*interactive, *realtimeProvider, *realtimeAudio)
	if err != nil {
		fmt.Fprintln(os.Stderr, "host:", err.Error())
		return 2
	}
	if !*interactive && strings.TrimSpace(*task) == "" {
		fmt.Fprintln(os.Stderr, "host: --task is required")
		return 2
	}
	if *maxSteps < 0 {
		fmt.Fprintln(os.Stderr, "host: --max-steps must be non-negative (0 = unlimited)")
		return 2
	}
	if *maxTokens <= 0 || *maxTokens > 1000000 {
		fmt.Fprintln(os.Stderr, "host: --max-tokens must be within [1,1000000]")
		return 2
	}
	policy, err := parseTurnPolicy(*turnPolicy)
	if err != nil {
		fmt.Fprintln(os.Stderr, "host:", err.Error())
		return 2
	}
	summaryPolicy, err := parseThinkingSummaryPolicy(*thinkingSummary)
	if err != nil {
		fmt.Fprintln(os.Stderr, "host:", err.Error())
		return 2
	}
	framePushPolicy, err := agentbackend.NormalizeFramePushPolicy(agentbackend.FramePushPolicy{
		Mode:      agentbackend.FramePushMode(*framePush),
		WindowMs:  *framePushWindow,
		MaxFrames: *framePushFrames,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "host:", err.Error())
		return 2
	}
	if *nativeInput && (!*interactive || realtimeProviderName != "" || *windowID != 0 || framePushPolicy.Mode == agentbackend.FramePushOff) {
		fmt.Fprintln(os.Stderr, "host: --native-input requires unpinned interactive text mode with automatic frames")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if !*interactive {
		timeoutCtx, timeoutCancel := context.WithTimeout(ctx, *timeout)
		defer timeoutCancel()
		ctx = timeoutCtx
	}

	reasoningEffort := strings.ToLower(strings.TrimSpace(*reasoning))
	runtimeSummaryState := newRuntimeThinkingSummaryState()
	result := hostResult{
		Provider:              strings.TrimSpace(*providerName),
		Model:                 strings.TrimSpace(*modelName),
		Reasoning:             reasoningEffort,
		ThinkingSummaryPolicy: effectiveThinkingSummaryPolicy(summaryPolicy, runtimeSummaryState),
		FramePushMode:         string(framePushPolicy.Mode),
		FramePushWindowMs:     framePushPolicy.WindowMs,
		FramePushMaxFrames:    framePushPolicy.MaxFrames,
		Limitations:           thinkingSummaryResultLimitations(summaryPolicy, reasoningEffort, runtimeSummaryState),
	}
	finalizeResult := func(res hostResult) hostResult {
		res.ThinkingSummaryPolicy = effectiveThinkingSummaryPolicy(summaryPolicy, runtimeSummaryState)
		res.FramePushMode = string(framePushPolicy.Mode)
		res.FramePushWindowMs = framePushPolicy.WindowMs
		res.FramePushMaxFrames = framePushPolicy.MaxFrames
		res.Limitations = thinkingSummaryResultLimitations(summaryPolicy, reasoningEffort, runtimeSummaryState)
		return res
	}
	writeResult := func(res hostResult) {
		res = finalizeResult(res)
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

	experimental := map[string]any{rtproto.Profile: map[string]any{"specVersion": rtproto.SpecVersionV2}}
	if *nativeInput {
		experimental[rtproto.NativeInputProfile] = true
	}
	initParams := map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"experimental": experimental,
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
	if *nativeInput {
		accepted, _ := initRes.Capabilities["experimental"].(map[string]any)
		if accepted[rtproto.NativeInputProfile] != true {
			return fail("runtime/initialize_failed", "Native input requires a matching runtime build")
		}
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
		NativeInput:  *nativeInput,
		StreamPrefix: "skydive",
		WindowID:     *windowID,
		MaxElements:  *maxElements,
	})
	if err != nil {
		stopSession(transport)
		return fail("host/adapter_failed", err.Error())
	}
	var traceStep func(agentopenai.StepSummary)
	if *interactive {
		traceStep = func(s agentopenai.StepSummary) {
			if s.ToolErrorReason != "" {
				emit("model_step decision=%s auto_frames=%d explicit_frames=%d attached=%d last_size=%dx%d native_input=%t blocker=%s screen_summary_chars=%d tool_error=%s", s.Decision, s.AutoFrames, s.RequestedFrames, s.Attached, s.Width, s.Height, *nativeInput, s.Blocker, s.ScreenSummaryChars, safeText(s.ToolErrorReason, 300))
				return
			}
			emit("model_step decision=%s auto_frames=%d explicit_frames=%d attached=%d last_size=%dx%d native_input=%t blocker=%s screen_summary_chars=%d", s.Decision, s.AutoFrames, s.RequestedFrames, s.Attached, s.Width, s.Height, *nativeInput, s.Blocker, s.ScreenSummaryChars)
		}
	}
	if !*safetyGuards {
		fmt.Fprintln(os.Stderr, "host: WARNING: safety guards are DISABLED (--safety-guards=false); all safety gates are bypassed")
	}
	provider, err := agentopenai.New(agentopenai.Config{
		NativeInput:         *nativeInput,
		DisableSafetyGuards: !*safetyGuards,
		OnStep:              traceStep,
		Endpoint:            *apiEndpoint,
		Model:               *modelName,
		ReasoningEffort:     *reasoning,
		ReasoningLogPath:    reasoningLogPathFromEnv(*reasoningLog, reasoningEffort),
		MaxTokens:           *maxTokens,
	})
	if err != nil {
		stopSession(transport)
		return fail("host/provider_failed", err.Error())
	}

	turnResultsCap := 4
	if *interactive {
		turnResultsCap = 16
	}
	turnResults := make(chan agentbackend.TurnResult, turnResultsCap)
	backend, err := agentbackend.New(ctx, agentbackend.Options{
		NativeInput: *nativeInput,
		Model: agentbackend.ModelConfig{
			Provider:      *providerName,
			Model:         *modelName,
			DisplayName:   "DeepSeek V4.1 Flash",
			Endpoint:      *apiEndpoint,
			CredentialEnv: *credentialEnv,
		},
		Provider:               provider,
		Adapter:                adapter,
		TurnPolicy:             policy,
		MaxSteps:               *maxSteps,
		FramePush:              framePushPolicy,
		SystemPrompt:           *instructions,
		DisableThinkingSummary: summaryPolicy == thinkingSummaryOff,
		DisableSafetyGuards:    !*safetyGuards,
		OnTurnResult: func(r agentbackend.TurnResult) {
			select {
			case turnResults <- r:
			default:
			}
		},
		OnAction: emitActionEvent,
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
		lastState := ""
		lastPhase := ""
		lastNotice := agentbackend.NoticeNone
		for ev := range statusCh {
			state := string(ev.Snapshot.State)
			if state != lastState {
				lastState = state
				emit("state=%s", safeText(state, 32))
			}
			phase := overlayPhaseForSnapshot(ev.Snapshot)
			if phase != lastPhase {
				lastPhase = phase
				emit("phase=%s", safeText(phase, 32))
			}
			lastNotice = logStatusNotice(lastNotice, ev)
			callCtx, callCancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
			var statusResult json.RawMessage
			if err := transport.Call(callCtx, "overlay.status", overlayStatusParams(ev.Snapshot, effectiveThinkingSummaryPolicy(summaryPolicy, runtimeSummaryState)), &statusResult); err == nil {
				runtimeSummaryState.applyOverlayStatusResult(statusResult)
			}
			callCancel()
		}
	}()

	// Forward authenticated runtime notifications for user overlay replies to
	// the backend input path. Dismiss/ignore replies never reach the model;
	// stop cancels the active turn; text and ack/clarify are ordinary
	// (untrusted) user input handled by the backend's configured turn policy.
	replyCtx, replyCancel := context.WithCancel(ctx)
	defer replyCancel()
	replyDone := make(chan struct{})
	close(replyDone)
	if notifCh, notifErr := transport.SubscribeNotifications(replyCtx); notifErr == nil && notifCh != nil {
		replyDone = make(chan struct{})
		go func() {
			defer close(replyDone)
			for {
				select {
				case <-replyCtx.Done():
					return
				case n, ok := <-notifCh:
					if !ok {
						return
					}
					if strings.TrimPrefix(n.Method, "notifications/") != "user_reply" {
						continue
					}
					handleUserReply(replyCtx, backend, n.Params)
				}
			}
		}()
	}

	if *interactive {
		env := &hostModeEnv{
			ctx:         ctx,
			transport:   transport,
			backend:     backend,
			turnResults: turnResults,
			baseResult: hostResult{
				Provider:    result.Provider,
				Model:       result.Model,
				SpecVersion: result.SpecVersion,
				Reasoning:   result.Reasoning,
			},
			finalizeResult: finalizeResult,
			writeResult:    writeResult,
			unsubscribe:    unsubscribe,
			statusDone:     statusDone,
			replyCancel:    replyCancel,
			replyDone:      replyDone,
			fail:           fail,
		}
		if realtimeProviderName != "" {
			result.Provider = realtimeProviderName
			result.Model = realtimeResolvedModel(realtimeProviderName, *realtimeModel)
			return runInteractiveRealtimeMode(env, os.Stdin, realtimeModeOptions{
				provider:      realtimeProviderName,
				model:         *realtimeModel,
				endpoint:      *realtimeEndpoint,
				credentialEnv: *realtimeCredentialEnv,
				audio:         *realtimeAudio,
				instructions:  *instructions,
				initialTask:   *task,
			})
		}
		return runInteractiveTextMode(env, os.Stdin, *task, strings.TrimSpace(*providerName), strings.TrimSpace(*modelName))
	}

	if err := backend.SubmitInput(ctx, *task); err != nil {
		_ = backend.Close(context.Background())
		unsubscribe()
		<-statusDone
		stopSession(transport)
		return fail("host/submit_failed", err.Error())
	}
	emit("submitted")

	turn, gotTurn := waitTurn(ctx, backend, turnResults)

	replyCancel()
	<-replyDone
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

// reasoningLogPathFromEnv resolves the opt-in reasoning sidecar path from the
// daily log directory supplied by Electron/launcher (OCU_DAILY_LOG_DIR), never
// a hardcoded system path. Disabled when the flag is off or reasoning is none.
func reasoningLogPathFromEnv(enabled bool, reasoningEffort string) string {
	if !enabled || strings.ToLower(strings.TrimSpace(reasoningEffort)) == "none" {
		return ""
	}
	dir := strings.TrimSpace(os.Getenv("OCU_DAILY_LOG_DIR"))
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "daily-reasoning.log")
}

// parseTurnPolicy validates the --turn-policy flag value.
func parseTurnPolicy(raw string) (agentbackend.TurnPolicy, error) {
	switch policy := agentbackend.TurnPolicy(strings.ToLower(strings.TrimSpace(raw))); policy {
	case agentbackend.TurnPolicyInterrupt, agentbackend.TurnPolicyQueue:
		return policy, nil
	default:
		return "", fmt.Errorf("--turn-policy must be %q or %q, got %q", agentbackend.TurnPolicyInterrupt, agentbackend.TurnPolicyQueue, raw)
	}
}

const (
	thinkingSummaryAuto            = "auto"
	thinkingSummaryOff             = "off"
	thinkingSummaryUnavailableCode = "thinking_summary_unavailable"
)

// parseThinkingSummaryPolicy validates the --thinking-summary flag value.
func parseThinkingSummaryPolicy(raw string) (string, error) {
	switch policy := strings.ToLower(strings.TrimSpace(raw)); policy {
	case thinkingSummaryAuto, thinkingSummaryOff:
		return policy, nil
	default:
		return "", fmt.Errorf("--thinking-summary must be %q or %q, got %q", thinkingSummaryAuto, thinkingSummaryOff, raw)
	}
}

func normalizeThinkingSummaryPolicy(policy string) string {
	if strings.ToLower(strings.TrimSpace(policy)) == thinkingSummaryOff {
		return thinkingSummaryOff
	}
	return thinkingSummaryAuto
}

// runtimeThinkingSummaryState tracks the additive runtime policy and
// allowlisted limitation learned from overlay.status results. It is guarded by
// its own mutex so the status goroutine and final result writer never race.
type runtimeThinkingSummaryState struct {
	mu          sync.Mutex
	policy      string
	limitations []string
}

func newRuntimeThinkingSummaryState() *runtimeThinkingSummaryState {
	return &runtimeThinkingSummaryState{policy: thinkingSummaryAuto}
}

func (st *runtimeThinkingSummaryState) overlayStatusPolicy() string {
	if st == nil {
		return thinkingSummaryAuto
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.policy == thinkingSummaryOff {
		return thinkingSummaryOff
	}
	return thinkingSummaryAuto
}

func (st *runtimeThinkingSummaryState) reportedLimitations() []string {
	if st == nil {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.limitations) == 0 {
		return nil
	}
	out := make([]string, len(st.limitations))
	copy(out, st.limitations)
	return out
}

// applyOverlayStatusResult decodes only the additive allowlisted fields from an
// overlay.status result. Old runtimes omit them and unknown/malformed values
// are ignored without changing state.
func (st *runtimeThinkingSummaryState) applyOverlayStatusResult(raw json.RawMessage) {
	if st == nil {
		return
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if rawPolicy, ok := obj["thinkingSummaryPolicy"]; ok {
		var policy string
		if err := json.Unmarshal(rawPolicy, &policy); err == nil {
			switch policy {
			case thinkingSummaryAuto, thinkingSummaryOff:
				st.policy = policy
			}
		}
	}
	if rawLimitations, ok := obj["limitations"]; ok {
		trimmed := strings.TrimSpace(string(rawLimitations))
		if strings.HasPrefix(trimmed, "[") {
			var items []json.RawMessage
			if err := json.Unmarshal(rawLimitations, &items); err == nil {
				observed := []string{}
				for _, item := range items {
					var text string
					if err := json.Unmarshal(item, &text); err != nil {
						continue
					}
					if text == thinkingSummaryUnavailableCode {
						observed = appendUniqueString(observed, text)
					}
				}
				st.limitations = observed
			}
		}
	}
}

// effectiveThinkingSummaryPolicy is off when the host CLI policy is off or the
// runtime reported off; otherwise auto.
func effectiveThinkingSummaryPolicy(hostPolicy string, runtimeState *runtimeThinkingSummaryState) string {
	if normalizeThinkingSummaryPolicy(hostPolicy) == thinkingSummaryOff {
		return thinkingSummaryOff
	}
	if runtimeState != nil && runtimeState.overlayStatusPolicy() == thinkingSummaryOff {
		return thinkingSummaryOff
	}
	return thinkingSummaryAuto
}

// thinkingSummaryLimitations returns the honest limitation signal when the
// optional provider-supplied thinking summary cannot be shown: either the host
// policy disables it, or the provider reasoning effort is "none" so no
// reasoning content will be supplied. It never claims missing model support
// otherwise.
func thinkingSummaryLimitations(policy, reasoning string) []string {
	var limitations []string
	if strings.ToLower(strings.TrimSpace(policy)) == thinkingSummaryOff ||
		strings.ToLower(strings.TrimSpace(reasoning)) == "none" {
		limitations = appendUniqueString(limitations, thinkingSummaryUnavailableCode)
	}
	return limitations
}

// thinkingSummaryResultLimitations dedupes the existing host/reasoning
// limitation with the allowlisted runtime-reported limitation.
func thinkingSummaryResultLimitations(hostPolicy, reasoning string, runtimeState *runtimeThinkingSummaryState) []string {
	var out []string
	for _, item := range thinkingSummaryLimitations(hostPolicy, reasoning) {
		out = appendUniqueString(out, item)
	}
	if runtimeState != nil {
		for _, item := range runtimeState.reportedLimitations() {
			if item == thinkingSummaryUnavailableCode {
				out = appendUniqueString(out, item)
			}
		}
	}
	if effectiveThinkingSummaryPolicy(hostPolicy, runtimeState) == thinkingSummaryOff {
		out = appendUniqueString(out, thinkingSummaryUnavailableCode)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func appendUniqueString(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

// waitTurn waits for the host's agent turns to settle. Under the interrupt
// policy the first non-superseded result ends the wait (a superseded result is
// an intermediate preemption and is skipped). Under the queue policy a
// completed turn may immediately start a queued reply, so the wait continues
// until the backend has no running turn and no queued input; closing the
// backend earlier would cancel the queued reply.
func waitTurn(ctx context.Context, backend *agentbackend.Backend, turnResults <-chan agentbackend.TurnResult) (agentbackend.TurnResult, bool) {
	var turn agentbackend.TurnResult
	queuePolicy := backend.Status().TurnPolicy == agentbackend.TurnPolicyQueue
	for {
		select {
		case turn = <-turnResults:
			if turn.Status == agentbackend.TurnStatusSuperseded {
				emit("turn_superseded")
				continue
			}
			if queuePolicy && !turnSettled(backend.Status(), turn) {
				continue
			}
			return turn, true
		case <-ctx.Done():
			cancelCtx, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
			_ = backend.Cancel(cancelCtx)
			cancelFn()
			select {
			case turn = <-turnResults:
				return turn, true
			case <-time.After(3 * time.Second):
				return turn, false
			}
		}
	}
}

// turnSettled reports whether a turn result is final for the queue policy: no
// turn is running, nothing is queued, and the result belongs to the latest turn
// (older results can still be buffered when a queued turn was cancelled).
func turnSettled(st agentbackend.StatusSnapshot, res agentbackend.TurnResult) bool {
	if st.TurnStatus == agentbackend.TurnStatusRunning || st.QueuedInputs > 0 {
		return false
	}
	if res.Status == agentbackend.TurnStatusCompleted && st.TurnStatus != agentbackend.TurnStatusCompleted {
		return false
	}
	if st.TurnID != 0 && res.TurnID != st.TurnID {
		return false
	}
	return true
}

func stopSession(transport *runtimeadapters.WindowsPipeTransport) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	overlayCtx, overlayCancel := context.WithTimeout(context.Background(), time.Second)
	var ignored json.RawMessage
	_ = transport.Call(overlayCtx, "overlay.status", map[string]any{
		"version":   1,
		"phase":     "closed",
		"updatedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}, &ignored)
	_ = transport.Call(overlayCtx, "overlay.show", map[string]any{
		"version": 1,
		"clear":   true,
	}, &ignored)
	overlayCancel()
	_ = transport.Call(ctx, "media.stop", map[string]any{"commandId": "host-media-stop-" + randomHex(8)}, &ignored)
	_ = transport.Call(ctx, "session.stop", map[string]any{"commandId": "host-session-stop-" + randomHex(8)}, &ignored)
}

// handleUserReply maps a validated runtime notifications/user_reply payload
// to the backend input/control path. It never logs reply text and never maps a
// reply to consent/protected-action approval.
func handleUserReply(ctx context.Context, backend *agentbackend.Backend, raw json.RawMessage) {
	var payload struct {
		Version    int    `json:"version"`
		Kind       string `json:"kind"`
		QuickReply string `json:"quickReply"`
		Text       string `json:"text"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Version != 1 {
		emit("user_reply_rejected reason=invalid_payload")
		return
	}
	switch payload.Kind {
	case "quick":
		switch payload.QuickReply {
		case "ack", "clarify":
			label := "确认/知道了"
			if payload.QuickReply == "clarify" {
				label = "需要澄清"
			}
			emit("user_reply kind=quick quick=%s", safeText(payload.QuickReply, 16))
			submitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			err := backend.SubmitInput(submitCtx, "用户通过 overlay 快捷回复："+label)
			cancel()
			if err != nil {
				emit("user_reply_submit_failed")
			}
		case "ignore":
			emit("user_reply kind=quick quick=ignore action=ignored")
		case "stop":
			emit("user_reply kind=quick quick=stop action=cancel")
			cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = backend.Cancel(cancelCtx)
			cancel()
		default:
			emit("user_reply_rejected reason=unsupported_quick_reply")
		}
	case "text":
		text := strings.TrimSpace(payload.Text)
		if text == "" || len([]rune(text)) > 500 {
			emit("user_reply_rejected reason=invalid_text")
			return
		}
		emit("user_reply kind=text")
		submitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := backend.SubmitInput(submitCtx, text)
		cancel()
		if err != nil {
			emit("user_reply_submit_failed")
		}
	default:
		emit("user_reply_rejected reason=unsupported_kind")
	}
}

// statusNoticeName maps a backend TurnNotice enum to a fixed allowlisted
// snake_case label. Unknown values map to "unknown" so no backend-provided
// text is ever logged. NoticeNone maps to "" and is not emitted.
func statusNoticeName(n agentbackend.TurnNotice) string {
	switch n {
	case agentbackend.NoticeNone:
		return ""
	case agentbackend.NoticeNewInputInterrupt:
		return "new_input_interrupt"
	case agentbackend.NoticeNewInputQueued:
		return "new_input_queued"
	case agentbackend.NoticeQueuedInputStarted:
		return "queued_input_started"
	case agentbackend.NoticeCancelled:
		return "cancelled"
	case agentbackend.NoticeClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// logStatusNotice emits a fixed EVENT notice=<name> line when a status event
// carries a changed notice and returns the latest observed notice for dedupe.
// It never logs snapshot text, prompts, observations or credentials.
func logStatusNotice(last agentbackend.TurnNotice, ev agentbackend.StatusEvent) agentbackend.TurnNotice {
	notice := ev.Notice
	if notice == "" {
		notice = ev.Snapshot.Notice
	}
	if notice == last {
		return last
	}
	if name := statusNoticeName(notice); name != "" {
		emit("notice=%s", name)
	}
	return notice
}

// overlayPhaseForSnapshot selects the additive overlay phase label enum from a
// sanitized backend status snapshot. Provider streaming phases win during a
// step; otherwise the coarse backend state maps to the optional supplementary
// phases. The coarse StateThinking state before the backend publishes an LLM
// phase (for example PhaseWaitingFT for the provider request) must stay hidden
// instead of displaying "thinking" prematurely. No prompts, observations,
// action text or credentials are included.
func overlayPhaseForSnapshot(s agentbackend.StatusSnapshot) string {
	if s.LLM != nil {
		switch s.LLM.Phase {
		case agentbackend.PhaseWaitingFT, agentbackend.PhaseThinking, agentbackend.PhaseDesigningAction:
			return string(s.LLM.Phase)
		}
	}
	switch s.State {
	case agentbackend.StateRequestingImages:
		return "requesting_images"
	case agentbackend.StateActing:
		return "acting"
	case agentbackend.StateAwaitingConsent:
		return "awaiting_consent"
	case agentbackend.StatePaused:
		return "paused"
	case agentbackend.StateError:
		return "error"
	case agentbackend.StateDone:
		return "done"
	case agentbackend.StateIdle:
		return "idle"
	case agentbackend.StateThinking:
		return "idle"
	default:
		return "unavailable"
	}
}

func overlayStatusParams(s agentbackend.StatusSnapshot, policy ...string) map[string]any {
	phase := overlayPhaseForSnapshot(s)
	effectivePolicy := thinkingSummaryAuto
	if len(policy) > 0 {
		effectivePolicy = normalizeThinkingSummaryPolicy(policy[0])
	}
	params := map[string]any{
		"version":   1,
		"phase":     phase,
		"updatedAt": s.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	if s.LLM != nil {
		if s.LLM.TurnID > 0 {
			params["turnId"] = s.LLM.TurnID
		}
		if s.LLM.Step > 0 {
			params["step"] = s.LLM.Step
		}
		if s.LLM.Seq > 0 {
			params["seq"] = s.LLM.Seq
		}
		if effectivePolicy != thinkingSummaryOff && phase == string(agentbackend.PhaseThinking) && s.LLM.ThinkingSummary != "" {
			params["thinkingSummary"] = s.LLM.ThinkingSummary
		}
	} else if s.TurnID > 0 {
		params["turnId"] = s.TurnID
	}
	return params
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

var (
	emitMu     sync.Mutex
	emitWriter io.Writer = os.Stdout
)

func emit(format string, args ...any) {
	emitMu.Lock()
	defer emitMu.Unlock()
	fmt.Fprintf(emitWriter, "EVENT "+format+"\n", args...)
}

func emitActionEvent(ev agentbackend.ActionEvent) {
	line := formatActionEventLine(ev)
	if line == "" {
		return
	}
	emit("%s", line)
}

func formatActionEventLine(ev agentbackend.ActionEvent) string {
	m := ev.ActionMetrics
	phase := safeText(ev.Phase, 16)
	if phase != "started" && phase != "finished" {
		return ""
	}
	prefix := fmt.Sprintf("action_%s step=%d action_id=%s type=%s target_kind=%s target=%s params=%s batch=%s",
		phase,
		m.Step,
		orDash(m.ActionID, 64),
		orDash(m.Type, 32),
		orDash(m.TargetKind, 32),
		orDash(m.TargetSummary, 240),
		orDash(m.ParamsSummary, 240),
		formatActionBatch(m),
	)
	if phase == "started" {
		return prefix
	}
	return fmt.Sprintf("%s status=%s delivery=%s error_code=%s error_message=%s window_discovery=%s bound_window_id=%d submit_ms=%.3f consent_required=%t consent_wait_ms=%.3f total_ms=%.3f",
		prefix,
		orDash(m.Status, 32),
		orDash(m.Delivery, 32),
		orDash(m.ErrorCode, 80),
		orDash(m.ErrorMessage, 200),
		orDash(m.WindowDiscovery, 240),
		m.BoundWindowID,
		m.SubmitMs,
		m.ConsentRequired,
		m.ConsentWaitMs,
		m.TotalMs,
	)
}

func formatActionBatch(m agentbackend.ActionMetrics) string {
	if m.BatchSize > 0 {
		return fmt.Sprintf("%d/%d", m.BatchIndex, m.BatchSize)
	}
	return "single"
}

func orDash(s string, max int) string {
	s = safeText(s, max)
	if s == "" {
		return "-"
	}
	return s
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
		emit("action_latency step=%d type=%s target_kind=%s status=%s delivery=%s error_code=%s error_message=%s submit_ms=%.3f consent_required=%t consent_wait_ms=%.3f total_ms=%.3f action_id=%s target=%s params=%s batch=%s window_discovery=%s bound_window_id=%d",
			action.Step, safeText(action.Type, 32), safeText(action.TargetKind, 32), safeText(action.Status, 32), safeText(action.Delivery, 32), safeText(action.ErrorCode, 80), safeText(action.ErrorMessage, 200),
			action.SubmitMs, action.ConsentRequired, action.ConsentWaitMs, action.TotalMs,
			orDash(action.ActionID, 64), orDash(action.TargetSummary, 240), orDash(action.ParamsSummary, 240), formatActionBatch(action),
			orDash(action.WindowDiscovery, 240), action.BoundWindowID)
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
