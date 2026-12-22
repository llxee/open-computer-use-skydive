package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/runtimeadapters"
)

const (
	maxStdinLineBytes          = 256 * 1024
	maxInteractiveTaskRunes    = 8000
	interactiveTurnDrainWait   = 4 * time.Second
	interactiveCancelTimeout   = 3 * time.Second
	interactiveCleanupTimeout  = 8 * time.Second
	interactiveStatusWaitLimit = 2 * time.Second
)

// stdinCommand is one JSON line accepted in interactive mode.
type stdinCommand struct {
	Type          string `json:"type"`
	Task          string `json:"task"`
	Text          string `json:"text"`
	PCMBase64     string `json:"pcmBase64"`
	Kind          string `json:"kind"`
	RunID         string `json:"runId"`
	TurnID        string `json:"turnId"`
	ChunkID       string `json:"chunkId"`
	PlayedAudioMs int    `json:"playedAudioMs"`
}

type interactiveCapabilitiesLine struct {
	TextInput   bool   `json:"textInput"`
	AudioInput  bool   `json:"audioInput"`
	AudioOutput bool   `json:"audioOutput"`
	Transport   string `json:"transport"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Realtime    bool   `json:"realtime"`
}

// realtimeCapabilitiesLine adds the realtime status/reason fields while the
// text-only capabilities line remains unchanged.
type realtimeCapabilitiesLine struct {
	TextInput   bool   `json:"textInput"`
	AudioInput  bool   `json:"audioInput"`
	AudioOutput bool   `json:"audioOutput"`
	Transport   string `json:"transport"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Realtime    bool   `json:"realtime"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
}

type stdinLine struct {
	text string
	err  error
}

type interactiveTurnOutcome struct {
	turn   agentbackend.TurnResult
	got    bool
	ctxErr error
}

// hostModeEnv carries the shared runtime/backend resources into the
// long-lived interactive mode so it can reuse them across tasks and clean them
// up on quit/EOF.
type hostModeEnv struct {
	ctx            context.Context
	transport      *runtimeadapters.WindowsPipeTransport
	backend        *agentbackend.Backend
	turnResults    <-chan agentbackend.TurnResult
	baseResult     hostResult
	finalizeResult func(hostResult) hostResult
	writeResult    func(hostResult)
	unsubscribe    func()
	statusDone     <-chan struct{}
	replyCancel    context.CancelFunc
	replyDone      <-chan struct{}
	fail           func(code, message string) int
}

func (env *hostModeEnv) cleanup() {
	if env == nil {
		return
	}
	if env.replyCancel != nil {
		env.replyCancel()
	}
	if env.replyDone != nil {
		<-env.replyDone
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), interactiveCleanupTimeout)
	_ = env.backend.Close(closeCtx)
	closeCancel()
	if env.unsubscribe != nil {
		env.unsubscribe()
	}
	if env.statusDone != nil {
		select {
		case <-env.statusDone:
		case <-time.After(interactiveStatusWaitLimit):
		}
	}
	stopSession(env.transport)
}

func newInteractiveCapabilitiesLine(provider, model string) interactiveCapabilitiesLine {
	return interactiveCapabilitiesLine{
		TextInput:   true,
		AudioInput:  false,
		AudioOutput: false,
		Transport:   "text",
		Provider:    provider,
		Model:       model,
		Realtime:    false,
	}
}

func hostResultLine(res hostResult) (string, error) {
	data, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func emitJSONLine(prefix string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	emitRawLine(prefix + " " + string(data))
}

func emitRawLine(line string) {
	emitMu.Lock()
	defer emitMu.Unlock()
	fmt.Fprintln(emitWriter, line)
}

func emitInteractiveCapabilities(provider, model string) {
	emitJSONLine("CAPABILITIES", newInteractiveCapabilitiesLine(provider, model))
}

// parseInteractiveTaskCommand extracts and validates the task text from a
// task/text command. It returns a non-empty error code and message when the
// command is invalid.
func parseInteractiveTaskCommand(cmd stdinCommand) (text string, errorCode string, errorMessage string) {
	raw := cmd.Task
	if strings.ToLower(strings.TrimSpace(cmd.Type)) == "text" {
		raw = cmd.Text
	}
	text = strings.TrimSpace(raw)
	if text == "" {
		return "", "host/invalid_input", "task text is required"
	}
	if utf8.RuneCountInString(text) > maxInteractiveTaskRunes {
		return "", "host/invalid_input", fmt.Sprintf("task text exceeds %d characters", maxInteractiveTaskRunes)
	}
	return text, "", ""
}

func readStdinLines(r io.Reader, maxLineBytes int) <-chan stdinLine {
	out := make(chan stdinLine, 8)
	go func() {
		defer close(out)
		scanner := bufio.NewScanner(r)
		initialCap := 64 * 1024
		if maxLineBytes > 0 && maxLineBytes < initialCap {
			initialCap = maxLineBytes
		}
		scanner.Buffer(make([]byte, 0, initialCap), maxLineBytes)
		for scanner.Scan() {
			out <- stdinLine{text: scanner.Text()}
		}
		if err := scanner.Err(); err != nil {
			out <- stdinLine{err: err}
		}
	}()
	return out
}

// runInteractiveTextMode keeps the runtime session/media/backend alive and
// serves newline-delimited JSON commands from stdin. It returns 0 on quit or
// EOF after cleanup.
func runInteractiveTextMode(env *hostModeEnv, stdin io.Reader, initialTask, providerName, modelName string) int {
	emitInteractiveCapabilities(providerName, modelName)
	emit("ready")

	turnDoneCh := make(chan interactiveTurnOutcome, 1)
	active := false
	var activeCancel context.CancelFunc

	emitResult := func(res hostResult) {
		res = env.finalizeResult(res)
		env.writeResult(res)
		if line, err := hostResultLine(res); err == nil {
			emitRawLine("RESULT " + line)
		}
	}
	errorResult := func(code, message string) hostResult {
		res := env.baseResult
		res.ErrorCode = code
		res.ErrorMessage = safeText(message, 400)
		return res
	}
	startTask := func(raw string) {
		text, code, message := parseInteractiveTaskCommand(stdinCommand{Type: "task", Task: raw})
		if code != "" {
			emitResult(errorResult(code, message))
			return
		}
		if active {
			emitResult(errorResult("host/busy", "a task is already running"))
			return
		}
		if err := env.backend.SubmitInput(env.ctx, text); err != nil {
			emitResult(errorResult("host/submit_failed", err.Error()))
			return
		}
		emit("submitted")
		active = true
		turnCtx, turnCancel := context.WithCancel(env.ctx)
		activeCancel = turnCancel
		go func() {
			turn, got := waitTurn(turnCtx, env.backend, env.turnResults)
			ctxErr := turnCtx.Err()
			turnCancel()
			turnDoneCh <- interactiveTurnOutcome{turn: turn, got: got, ctxErr: ctxErr}
		}()
	}
	handleOutcome := func(outcome interactiveTurnOutcome) {
		active = false
		activeCancel = nil
		res := env.baseResult
		st := env.backend.Status()
		res.State = string(st.State)
		res.TurnStatus = string(st.TurnStatus)
		res.Usage = st.Usage
		if outcome.got && outcome.turn.Metrics != nil {
			res.Metrics = outcome.turn.Metrics
			emitMetrics(outcome.turn.Metrics)
		}
		if st.LastError != nil {
			res.ErrorCode = st.LastError.Code
			res.ErrorMessage = st.LastError.Message
		}
		if outcome.got {
			switch outcome.turn.Status {
			case agentbackend.TurnStatusCompleted:
				res.OK = true
				res.FinalAnswer = outcome.turn.FinalAnswer
				res.ErrorCode = ""
				res.ErrorMessage = ""
				emit("turn_completed")
			case agentbackend.TurnStatusFailed:
				if outcome.turn.Error != nil {
					res.ErrorCode = string(outcome.turn.Error.Code)
					res.ErrorMessage = outcome.turn.Error.Message
				}
				emit("turn_failed code=%s", safeText(res.ErrorCode, 80))
			default:
				res.ErrorCode = "host/turn_not_completed"
				res.ErrorMessage = "turn ended without completion"
				emit("turn_ended status=%s", safeText(string(outcome.turn.Status), 32))
			}
		} else {
			if env.ctx.Err() != nil || outcome.ctxErr != nil {
				res.ErrorCode = "host/timeout_or_cancelled"
				res.ErrorMessage = "agent turn did not complete before timeout/cancel"
			} else if res.ErrorCode == "" {
				res.ErrorCode = "host/no_turn_result"
				res.ErrorMessage = "agent turn produced no result"
			}
			emit("turn_failed code=%s", safeText(res.ErrorCode, 80))
		}
		emitResult(res)
	}
	shutdownActive := func() {
		if !active {
			return
		}
		if activeCancel != nil {
			activeCancel()
		}
		select {
		case <-turnDoneCh:
			active = false
			activeCancel = nil
		case <-time.After(interactiveTurnDrainWait):
		}
	}
	if strings.TrimSpace(initialTask) != "" {
		startTask(initialTask)
	}
	lines := readStdinLines(stdin, maxStdinLineBytes)
	for {
		select {
		case <-env.ctx.Done():
			shutdownActive()
			env.cleanup()
			return 0
		case outcome := <-turnDoneCh:
			handleOutcome(outcome)
		case line, ok := <-lines:
			if !ok {
				shutdownActive()
				env.cleanup()
				return 0
			}
			if line.err != nil {
				emitResult(errorResult("host/invalid_input", line.err.Error()))
				shutdownActive()
				env.cleanup()
				return 1
			}
			raw := strings.TrimSpace(line.text)
			if raw == "" {
				continue
			}
			var cmd stdinCommand
			if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
				emitResult(errorResult("host/invalid_input", "invalid JSON command"))
				continue
			}
			switch strings.ToLower(strings.TrimSpace(cmd.Type)) {
			case "task":
				startTask(cmd.Task)
			case "text":
				startTask(cmd.Text)
			case "cancel":
				if active {
					cancelCtx, cancel := context.WithTimeout(context.Background(), interactiveCancelTimeout)
					_ = env.backend.Cancel(cancelCtx)
					cancel()
					emit("cancel_requested")
				} else {
					emit("idle")
				}
			case "quit":
				shutdownActive()
				env.cleanup()
				return 0
			default:
				emitResult(errorResult("host/invalid_command", "unsupported command type"))
			}
		}
	}
}
