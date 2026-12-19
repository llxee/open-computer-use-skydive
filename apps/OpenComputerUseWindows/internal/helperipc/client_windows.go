//go:build windows

package helperipc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	helperProtocolVersion = "0.1"
	helperAPIVersion      = "0.1"
	helperPipeBufferSize  = 64 * 1024
	helperHelloID         = uint64(1)
)

var errPipeAcceptTimeout = errors.New("helperipc: pipe accept timed out")

// Options configures Start. Pipe names must be complete \\.\pipe\... paths
// supplied by the caller (GeneratePipeNames can create fresh ones).
// SecurityDescriptor should be the current-user+SYSTEM protected SDDL produced
// by runtimecmd (e.g. "D:P(A;;GA;;;SY)(A;;GA;;;<userSID>)"); an empty value is
// rejected because winio would otherwise fall back to a non-restrictive DACL.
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
	// OnSample is called synchronously from the media reader goroutine for each
	// decoded H.264 sample. It must be fast and non-blocking; helperipc does not
	// buffer samples and does not recover panics.
	OnSample func(sample Sample)
	// OnImage is called synchronously from the media reader goroutine for each
	// decoded image-tap JPEG frame (FrameTypeImage). Like OnSample it must be
	// fast and non-blocking; image bytes alias the frame buffer only during the
	// callback.
	OnImage func(sample ImageSample)
	// OnMediaClosed is called when the media pipe fails unexpectedly (not on
	// an intentional Close/Shutdown).
	OnMediaClosed func(err error)
}

type callResult struct {
	result json.RawMessage
	err    *HelperError
}

// Helper is a running helper process and its control/media pipe connections.
type Helper struct {
	opts           Options
	runtimePID     int
	controlTimeout time.Duration
	captureTimeout time.Duration

	controlConn net.Conn
	mediaConn   net.Conn

	capabilities  map[string]any
	helperVersion string

	alive       atomic.Bool
	intentional atomic.Bool
	interrupted atomic.Bool

	writeMu  sync.Mutex
	writeSeq uint64

	nextID atomic.Uint64

	ctrlMu      sync.Mutex
	terminated  bool
	terminalErr *HelperError
	pending     map[uint64]chan callResult

	closeOnce sync.Once

	procMu     sync.Mutex
	procHandle windows.Handle
	jobHandle  windows.Handle
	pid        int
	exitCode   uint32
	waitDone   chan struct{}
}

func generateToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func validateStartOptions(opts *Options) error {
	if opts.ExecutablePath == "" {
		return newHelperUnavailable("helper executable path is empty")
	}
	info, err := os.Stat(opts.ExecutablePath)
	if err != nil {
		return newHelperUnavailable("helper executable is unavailable")
	}
	if info.IsDir() {
		return newHelperUnavailable("helper executable path is a directory")
	}
	if opts.ControlPipe == "" || opts.MediaPipe == "" {
		return newHelperUnavailable("helper pipe names are required")
	}
	if opts.ControlPipe == opts.MediaPipe {
		return newHelperUnavailable("helper control and media pipe names must differ")
	}
	if opts.SecurityDescriptor == "" {
		return newHelperUnavailable("helper pipe security descriptor is required")
	}
	return nil
}

// Start launches the native helper with a kill-on-close Job Object, accepts
// its control and media pipe connections, performs the control hello
// handshake, and starts the reader goroutines. The runtime is the pipe server
// and sends the first request (hello, id=1); the helper connects and replies
// with {helperVersion, apiVersion, protocolVersion, capabilities}.
func Start(opts Options) (*Helper, error) {
	if err := validateStartOptions(&opts); err != nil {
		return nil, err
	}
	runtimePID := opts.RuntimePID
	if runtimePID <= 0 {
		runtimePID = os.Getpid()
	}
	controlTimeout := opts.ControlTimeout
	if controlTimeout <= 0 {
		controlTimeout = 5 * time.Second
	}
	captureTimeout := opts.CaptureTimeout
	if captureTimeout <= 0 {
		captureTimeout = 5 * time.Second
	}

	token, err := generateToken()
	if err != nil {
		return nil, newHelperUnavailable("failed to generate helper token")
	}

	var (
		controlListener net.Listener
		mediaListener   net.Listener
		controlConn     net.Conn
		mediaConn       net.Conn
		procHandle      windows.Handle
		jobHandle       windows.Handle
		pid             int
		success         bool
	)
	defer func() {
		if success {
			return
		}
		if controlConn != nil {
			_ = controlConn.Close()
		}
		if mediaConn != nil {
			_ = mediaConn.Close()
		}
		if controlListener != nil {
			_ = controlListener.Close()
		}
		if mediaListener != nil {
			_ = mediaListener.Close()
		}
		if jobHandle != 0 {
			_ = windows.CloseHandle(jobHandle)
		}
		if procHandle != 0 {
			_ = windows.TerminateProcess(procHandle, 1)
			_, _ = windows.WaitForSingleObject(procHandle, 2000)
			_ = windows.CloseHandle(procHandle)
		}
	}()

	controlListener, err = winio.ListenPipe(opts.ControlPipe, &winio.PipeConfig{
		// go-winio sets FILE_PIPE_REJECT_REMOTE_CLIENTS for named pipes.
		SecurityDescriptor: opts.SecurityDescriptor,
		InputBufferSize:    helperPipeBufferSize,
		OutputBufferSize:   helperPipeBufferSize,
	})
	if err != nil {
		return nil, newHelperUnavailable("failed to listen on helper control pipe")
	}
	mediaListener, err = winio.ListenPipe(opts.MediaPipe, &winio.PipeConfig{
		SecurityDescriptor: opts.SecurityDescriptor,
		InputBufferSize:    helperPipeBufferSize,
		OutputBufferSize:   helperPipeBufferSize,
	})
	if err != nil {
		return nil, newHelperUnavailable("failed to listen on helper media pipe")
	}

	jobHandle, err = createKillOnCloseJob()
	if err != nil {
		return nil, newHelperUnavailable("failed to create helper job object")
	}

	env := helperEnvironment(os.Environ(), opts, token, runtimePID)
	procHandle, pid, err = startHelperProcess(opts.ExecutablePath, env, jobHandle)
	if err != nil {
		return nil, newHelperUnavailable("failed to start helper process")
	}

	// Accept both pipes concurrently: the helper may dial either pipe first.
	controlConn, mediaConn, err = acceptPipePair(controlListener, mediaListener, controlTimeout)
	if err != nil {
		if errors.Is(err, errPipeAcceptTimeout) {
			return nil, newHelperUnavailable("helper did not connect to IPC pipes in time")
		}
		return nil, newHelperUnavailable("failed to accept helper IPC connection")
	}
	_ = controlListener.Close()
	_ = mediaListener.Close()
	controlListener = nil
	mediaListener = nil

	helloPayload, err := MarshalRequest(helperHelloID, "hello", map[string]any{
		"token":           token,
		"protocolVersion": helperProtocolVersion,
		"runtimePid":      runtimePID,
		"clientVersion":   opts.RuntimeVersion,
	})
	if err != nil {
		return nil, newHelperUnavailable("failed to encode helper handshake")
	}
	deadline := time.Now().Add(controlTimeout)
	if err := writeFrame(controlConn, FrameTypeControl, 1, helloPayload, deadline); err != nil {
		return nil, classifyHandshakeError(err, "helper handshake write failed")
	}
	_ = controlConn.SetReadDeadline(deadline)
	frameType, seq, payload, err := DecodeFrame(controlConn)
	_ = controlConn.SetReadDeadline(time.Time{})
	if err != nil {
		return nil, classifyHandshakeError(err, "helper handshake read failed")
	}
	if frameType != FrameTypeControl {
		return nil, newHelperProtocolError("unexpected frame type during helper handshake")
	}
	if seq != 1 {
		return nil, newHelperProtocolError("unexpected frame sequence during helper handshake")
	}
	responseID, resultRaw, rpcErr, err := UnmarshalResponse(payload)
	if err != nil {
		return nil, newHelperProtocolError("invalid helper handshake response")
	}
	if responseID != helperHelloID {
		return nil, newHelperProtocolError("unexpected helper handshake response id")
	}
	if rpcErr != nil {
		return nil, helperErrorFromRPC(rpcErr)
	}
	helperVersion, capabilities, herr := parseHelloResult(resultRaw)
	if herr != nil {
		return nil, herr
	}

	if res, werr := windows.WaitForSingleObject(procHandle, 0); werr == nil && res == windows.WAIT_OBJECT_0 {
		return nil, newHelperUnavailable("helper process exited during startup")
	}

	h := &Helper{
		opts:           opts,
		runtimePID:     runtimePID,
		controlTimeout: controlTimeout,
		captureTimeout: captureTimeout,
		controlConn:    controlConn,
		mediaConn:      mediaConn,
		capabilities:   capabilities,
		helperVersion:  helperVersion,
		writeSeq:       1, // hello request consumed outgoing sequence 1
		pending:        make(map[uint64]chan callResult),
		procHandle:     procHandle,
		jobHandle:      jobHandle,
		pid:            pid,
		waitDone:       make(chan struct{}),
	}
	h.nextID.Store(1) // first post-handshake request id is 2

	success = true
	h.alive.Store(true)
	go h.monitorProcess(procHandle)
	go h.controlReadLoop()
	go h.mediaReadLoop()
	return h, nil
}

func parseHelloResult(result json.RawMessage) (helperVersion string, capabilities map[string]any, herr *HelperError) {
	var body struct {
		HelperVersion   string         `json:"helperVersion"`
		APIVersion      string         `json:"apiVersion"`
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &body); err != nil {
		return "", nil, newHelperProtocolError("invalid helper handshake result")
	}
	if body.APIVersion != helperAPIVersion || body.ProtocolVersion != helperProtocolVersion {
		return "", nil, newHelperVersionMismatch("helper protocol version mismatch")
	}
	if body.Capabilities == nil {
		body.Capabilities = map[string]any{}
	}
	return body.HelperVersion, body.Capabilities, nil
}

func classifyHandshakeError(err error, message string) *HelperError {
	if errors.Is(err, ErrProtocol) {
		return newHelperProtocolError(message)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return newHelperUnavailable("helper handshake timed out")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newHelperUnavailable("helper handshake timed out")
	}
	return newHelperUnavailable(message)
}

// writeFrame writes one framed message with a write deadline. EncodeFrame
// errors wrap ErrProtocol; transport errors are returned as-is.
func writeFrame(conn net.Conn, frameType uint16, seq uint64, payload []byte, deadline time.Time) error {
	frame, err := EncodeFrame(frameType, seq, payload)
	if err != nil {
		return err
	}
	if deadline.IsZero() {
		deadline = time.Now().Add(5 * time.Second)
	}
	_ = conn.SetWriteDeadline(deadline)
	defer conn.SetWriteDeadline(time.Time{}) //nolint:errcheck
	for len(frame) > 0 {
		n, err := conn.Write(frame)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}

type pipeAcceptResult struct {
	conn    net.Conn
	err     error
	control bool
}

func acceptPipePair(controlListener, mediaListener net.Listener, timeout time.Duration) (controlConn, mediaConn net.Conn, err error) {
	results := make(chan pipeAcceptResult, 2)
	go func() {
		conn, acceptErr := controlListener.Accept()
		results <- pipeAcceptResult{conn: conn, err: acceptErr, control: true}
	}()
	go func() {
		conn, acceptErr := mediaListener.Accept()
		results <- pipeAcceptResult{conn: conn, err: acceptErr}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	closeAll := func() {
		_ = controlListener.Close()
		_ = mediaListener.Close()
		if controlConn != nil {
			_ = controlConn.Close()
			controlConn = nil
		}
		if mediaConn != nil {
			_ = mediaConn.Close()
			mediaConn = nil
		}
	}
	drain := func(n int) {
		if n <= 0 {
			return
		}
		drainTimer := time.NewTimer(200 * time.Millisecond)
		defer drainTimer.Stop()
		for i := 0; i < n; i++ {
			select {
			case res := <-results:
				if res.conn != nil {
					_ = res.conn.Close()
				}
			case <-drainTimer.C:
				return
			}
		}
	}

	received := 0
	for received < 2 {
		select {
		case res := <-results:
			received++
			if res.err != nil {
				closeAll()
				drain(2 - received)
				return nil, nil, res.err
			}
			if res.control {
				controlConn = res.conn
			} else {
				mediaConn = res.conn
			}
		case <-timer.C:
			closeAll()
			drain(2 - received)
			return nil, nil, errPipeAcceptTimeout
		}
	}
	return controlConn, mediaConn, nil
}

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func startHelperProcess(executablePath string, env []string, job windows.Handle) (procHandle windows.Handle, pid int, err error) {
	appName, err := windows.UTF16PtrFromString(executablePath)
	if err != nil {
		return 0, 0, err
	}
	commandLine, err := windows.UTF16PtrFromString(windows.EscapeArg(executablePath))
	if err != nil {
		return 0, 0, err
	}
	envBlock, err := buildEnvBlock(env)
	if err != nil {
		return 0, 0, err
	}
	var envPtr *uint16
	if len(envBlock) > 0 {
		envPtr = &envBlock[0]
	}
	var startupInfo windows.StartupInfo
	startupInfo.Cb = uint32(unsafe.Sizeof(startupInfo))
	var procInfo windows.ProcessInformation
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	err = windows.CreateProcess(
		appName,
		commandLine,
		nil,
		nil,
		false,
		flags,
		envPtr,
		nil,
		&startupInfo,
		&procInfo,
	)
	if err != nil {
		return 0, 0, err
	}

	cleanupFailedStart := func() {
		_ = windows.TerminateProcess(procInfo.Process, 1)
		_, _ = windows.WaitForSingleObject(procInfo.Process, 2000)
		_ = windows.CloseHandle(procInfo.Process)
		_ = windows.CloseHandle(procInfo.Thread)
	}
	if err := windows.AssignProcessToJobObject(job, procInfo.Process); err != nil {
		cleanupFailedStart()
		return 0, 0, fmt.Errorf("assign helper to job object: %w", err)
	}
	if _, err := windows.ResumeThread(procInfo.Thread); err != nil {
		cleanupFailedStart()
		return 0, 0, fmt.Errorf("resume helper process: %w", err)
	}
	_ = windows.CloseHandle(procInfo.Thread)
	return procInfo.Process, int(procInfo.ProcessId), nil
}

func helperEnvironment(base []string, opts Options, token string, runtimePID int) []string {
	out := make([]string, 0, len(base)+5)
	for _, entry := range base {
		key := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			key = entry[:idx]
		}
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "OCU_HELPER_") {
			continue
		}
		if strings.HasPrefix(upper, "OPEN_COMPUTER_USE_ALLOW_GLOBAL_POINTER_FALLBACKS") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		"OCU_HELPER_CONTROL_PIPE="+opts.ControlPipe,
		"OCU_HELPER_MEDIA_PIPE="+opts.MediaPipe,
		"OCU_HELPER_TOKEN="+token,
		"OCU_HELPER_RUNTIME_PID="+strconv.Itoa(runtimePID),
		"OCU_HELPER_CLIENT_VERSION="+opts.RuntimeVersion,
	)
	return out
}

func buildEnvBlock(entries []string) ([]uint16, error) {
	parts := make([][]uint16, 0, len(entries))
	total := 1
	for _, entry := range entries {
		encoded, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		parts = append(parts, encoded)
		total += len(encoded)
	}
	block := make([]uint16, 0, total+1)
	for _, part := range parts {
		block = append(block, part...)
	}
	block = append(block, 0)
	return block, nil
}

func (h *Helper) monitorProcess(proc windows.Handle) {
	_, _ = windows.WaitForSingleObject(proc, windows.INFINITE)
	var code uint32
	_ = windows.GetExitCodeProcess(proc, &code)
	h.procMu.Lock()
	if h.procHandle == proc {
		h.procHandle = 0
	}
	_ = windows.CloseHandle(proc)
	h.exitCode = code
	h.procMu.Unlock()
	close(h.waitDone)
	h.terminate(newHelperUnavailable("helper process exited"))
}

func (h *Helper) stopProcess() {
	h.procMu.Lock()
	proc := h.procHandle
	if proc != 0 {
		_ = windows.TerminateProcess(proc, 1)
	}
	job := h.jobHandle
	h.jobHandle = 0
	h.procMu.Unlock()
	if job != 0 {
		// KILL_ON_JOB_CLOSE terminates any remaining helper child processes.
		_ = windows.CloseHandle(job)
	}
	select {
	case <-h.waitDone:
	case <-time.After(2 * time.Second):
	}
}

func (h *Helper) terminate(err *HelperError) {
	if err == nil {
		err = newHelperUnavailable("helper is unavailable")
	}
	h.closeOnce.Do(func() {
		h.ctrlMu.Lock()
		h.terminated = true
		h.terminalErr = cloneHelperError(err)
		pending := h.pending
		h.pending = nil
		h.ctrlMu.Unlock()

		h.alive.Store(false)
		for _, ch := range pending {
			select {
			case ch <- callResult{err: cloneHelperError(err)}:
			default:
			}
		}
		if h.controlConn != nil {
			_ = h.controlConn.Close()
		}
		if h.mediaConn != nil {
			_ = h.mediaConn.Close()
		}
		h.stopProcess()
	})
}

func (h *Helper) terminalError() *HelperError {
	h.ctrlMu.Lock()
	defer h.ctrlMu.Unlock()
	if !h.terminated {
		return nil
	}
	if h.terminalErr == nil {
		return newHelperUnavailable("helper is unavailable")
	}
	return cloneHelperError(h.terminalErr)
}

func (h *Helper) failProtocol(message string) *HelperError {
	herr := newHelperProtocolError(message)
	h.terminate(herr)
	return herr
}

func (h *Helper) removePending(id uint64, ch chan callResult) {
	h.ctrlMu.Lock()
	if existing, ok := h.pending[id]; ok && existing == ch {
		delete(h.pending, id)
	}
	h.ctrlMu.Unlock()
}

func (h *Helper) writeControlFrame(payload []byte, deadline time.Time) error {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	seq := h.writeSeq + 1
	if err := writeFrame(h.controlConn, FrameTypeControl, seq, payload, deadline); err != nil {
		return err
	}
	h.writeSeq = seq
	return nil
}

// Alive reports whether the helper is considered connected/running.
func (h *Helper) Alive() bool {
	if h == nil {
		return false
	}
	return h.alive.Load()
}

// Capabilities returns a copy of the capabilities object reported in the
// hello handshake result.
func (h *Helper) Capabilities() map[string]any {
	if h == nil {
		return nil
	}
	return cloneStringMap(h.capabilities)
}

// HelperVersion returns the helperVersion reported in the hello handshake.
func (h *Helper) HelperVersion() string {
	if h == nil {
		return ""
	}
	return h.helperVersion
}

// PID returns the helper process id.
func (h *Helper) PID() int {
	if h == nil {
		return 0
	}
	return h.pid
}

// Interrupted reports whether a capture.interrupted notification has been
// observed since the last successful CaptureStop (or CaptureStart).
func (h *Helper) Interrupted() bool {
	if h == nil {
		return false
	}
	return h.interrupted.Load()
}

func timeoutHelperError(err error) *HelperError {
	reason := "timeout"
	if errors.Is(err, context.Canceled) {
		reason = "canceled"
	}
	return &HelperError{
		OcuCode:   CodeHelperUnavailable,
		Message:   "helper request failed: " + reason,
		Retryable: true,
		Details:   map[string]any{"reason": reason},
	}
}

func normalizeParams(params map[string]any) map[string]any {
	if params == nil {
		return map[string]any{}
	}
	return params
}

func (h *Helper) callRaw(ctx context.Context, method string, params map[string]any, timeout time.Duration) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, timeoutHelperError(err)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	id := h.nextID.Add(1)
	payload, err := MarshalRequest(id, method, normalizeParams(params))
	if err != nil {
		return nil, newHelperProtocolError("failed to encode helper request")
	}
	ch := make(chan callResult, 1)
	h.ctrlMu.Lock()
	if h.terminated {
		terminal := cloneHelperError(h.terminalErr)
		h.ctrlMu.Unlock()
		if terminal == nil {
			terminal = newHelperUnavailable("helper is unavailable")
		}
		return nil, terminal
	}
	if h.pending == nil {
		h.pending = make(map[uint64]chan callResult)
	}
	h.pending[id] = ch
	h.ctrlMu.Unlock()

	if callCtx.Err() != nil {
		h.removePending(id, ch)
		return nil, timeoutHelperError(callCtx.Err())
	}
	deadline, _ := callCtx.Deadline()
	if err := h.writeControlFrame(payload, deadline); err != nil {
		h.removePending(id, ch)
		if errors.Is(err, ErrProtocol) {
			return nil, newHelperProtocolError("failed to encode helper request")
		}
		if callCtx.Err() != nil {
			return nil, timeoutHelperError(callCtx.Err())
		}
		if terminal := h.terminalError(); terminal != nil {
			return nil, terminal
		}
		herr := newHelperUnavailable("helper control pipe write failed")
		h.terminate(herr)
		return nil, cloneHelperError(herr)
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, cloneHelperError(res.err)
		}
		return res.result, nil
	case <-callCtx.Done():
		h.removePending(id, ch)
		// Prefer a response that raced with the deadline if it already arrived.
		select {
		case res := <-ch:
			if res.err != nil {
				return nil, cloneHelperError(res.err)
			}
			return res.result, nil
		default:
		}
		return nil, timeoutHelperError(callCtx.Err())
	}
}

func (h *Helper) decodeResultObject(raw json.RawMessage) (map[string]any, *HelperError) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, h.failProtocol("helper returned invalid result object")
	}
	return obj, nil
}

func (h *Helper) callMapWithTimeout(ctx context.Context, method string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	raw, err := h.callRaw(ctx, method, params, timeout)
	if err != nil {
		return nil, err
	}
	obj, herr := h.decodeResultObject(raw)
	if herr != nil {
		return nil, herr
	}
	return obj, nil
}

// Call sends an arbitrary control request and decodes its result object. It is
// intended for protocol helper methods; high-level callers should prefer the
// typed methods below.
func (h *Helper) Call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	return h.callMapWithTimeout(ctx, method, params, h.controlTimeout)
}

// CapabilitiesGet requests fresh capabilities via capabilities.get {}.
func (h *Helper) CapabilitiesGet(ctx context.Context) (map[string]any, error) {
	result, err := h.callMapWithTimeout(ctx, "capabilities.get", map[string]any{}, h.controlTimeout)
	if err != nil {
		return nil, err
	}
	if raw, ok := result["capabilities"]; ok {
		caps, ok := raw.(map[string]any)
		if !ok {
			return nil, h.failProtocol("helper returned invalid capabilities result")
		}
		return cloneStringMap(caps), nil
	}
	return result, nil
}

// Ping sends health.ping {nonce} and verifies result.nonce equals nonce.
func (h *Helper) Ping(ctx context.Context, nonce string) error {
	result, err := h.callMapWithTimeout(ctx, "health.ping", map[string]any{"nonce": nonce}, h.controlTimeout)
	if err != nil {
		return err
	}
	got, ok := result["nonce"].(string)
	if !ok || got != nonce {
		return h.failProtocol("helper ping response mismatch")
	}
	return nil
}

// CaptureStart sends capture.start {scope, options} and returns the result
// object unchanged. A successful start clears the interrupted flag.
func (h *Helper) CaptureStart(ctx context.Context, scope map[string]any, options map[string]any) (map[string]any, error) {
	if scope == nil {
		scope = map[string]any{}
	}
	if options == nil {
		options = map[string]any{}
	}
	if err := ValidateCaptureStartOptions(options); err != nil {
		return nil, err
	}
	params := map[string]any{
		"scope":   scope,
		"options": options,
	}
	result, err := h.callMapWithTimeout(ctx, "capture.start", params, h.captureTimeout)
	if err != nil {
		return nil, err
	}
	h.interrupted.Store(false)
	return result, nil
}

// CaptureConfigure sends capture.configure {scalePercent?, maxFps?,
// bitrateKbps?, requestKeyframe?} and returns the helper result object
// unchanged. Options are validated client-side before the request is sent.
func (h *Helper) CaptureConfigure(ctx context.Context, options CaptureConfigureOptions) (map[string]any, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	return h.callMapWithTimeout(ctx, "capture.configure", options.Params(), h.controlTimeout)
}

// CaptureStop sends capture.stop {} and clears the interrupted flag on success.
func (h *Helper) CaptureStop(ctx context.Context) error {
	if _, err := h.callMapWithTimeout(ctx, "capture.stop", map[string]any{}, h.captureTimeout); err != nil {
		return err
	}
	h.interrupted.Store(false)
	return nil
}

// MediaStatus queries media.feedback without changing bitrate/fps/keyframe
// and returns the helper's current live capture status (actual params,
// measuredFps, image tap counters, skipped/dropped frames).
func (h *Helper) MediaStatus(ctx context.Context) (map[string]any, error) {
	return h.callMapWithTimeout(ctx, "media.feedback", map[string]any{}, h.controlTimeout)
}

// Feedback sends media.feedback with only the provided fields plus
// requestKeyframe.
func (h *Helper) Feedback(ctx context.Context, targetBitrateKbps *int, fps *int, requestKeyframe bool) error {
	params := map[string]any{"requestKeyframe": requestKeyframe}
	if targetBitrateKbps != nil {
		params["targetBitrateKbps"] = *targetBitrateKbps
	}
	if fps != nil {
		params["fps"] = *fps
	}
	_, err := h.callMapWithTimeout(ctx, "media.feedback", params, h.controlTimeout)
	return err
}

// Shutdown sends shutdown {}, requires result {ok:true}, gives the helper a
// short bounded window to exit, then stops/reaps it via Close.
func (h *Helper) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := h.callRaw(ctx, "shutdown", map[string]any{}, h.controlTimeout)
	if err != nil {
		return err
	}
	var result struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.OK == nil || !*result.OK {
		return h.failProtocol("helper returned invalid shutdown result")
	}
	h.intentional.Store(true)
	wait := time.Second
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			wait = 0
		} else if remaining < wait {
			wait = remaining
		}
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-h.waitDone:
		case <-timer.C:
		}
		timer.Stop()
	}
	h.Close()
	return nil
}

// Close is idempotent. It closes pipes, terminates/reaps the helper process
// (the kill-on-close Job Object also tears down any children), and releases the
// job handle. It does not wait for reader goroutines, so it is safe to call
// from callbacks.
func (h *Helper) Close() {
	if h == nil {
		return
	}
	h.intentional.Store(true)
	h.terminate(newHelperUnavailable("helper closed"))
}

// Wait blocks until the helper process has exited or ctx is done.
func (h *Helper) Wait(ctx context.Context) error {
	if h == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-h.waitDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func decodeParams(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, err
	}
	if params == nil {
		params = map[string]any{}
	}
	return params, nil
}

func (h *Helper) handleResponse(id uint64, result json.RawMessage, rpcErr *RPCError) {
	h.ctrlMu.Lock()
	ch, ok := h.pending[id]
	if ok {
		delete(h.pending, id)
	}
	h.ctrlMu.Unlock()
	if !ok {
		// Unknown response id: ignore.
		return
	}
	if rpcErr != nil {
		ch <- callResult{err: helperErrorFromRPC(rpcErr)}
		return
	}
	copied := append(json.RawMessage(nil), result...)
	ch <- callResult{result: copied}
}

func (h *Helper) handleNotification(method string, paramsRaw json.RawMessage) error {
	params, err := decodeParams(paramsRaw)
	if err != nil {
		return err
	}
	if method == "capture.interrupted" {
		h.interrupted.Store(true)
		if h.opts.OnInterrupted != nil {
			h.opts.OnInterrupted(cloneStringMap(params))
		}
	}
	// log.event payloads are never logged or printed by this package; only the
	// optional OnNotification callback may observe them.
	if h.opts.OnNotification != nil {
		h.opts.OnNotification(method, cloneStringMap(params))
	}
	return nil
}

func (h *Helper) notifyUnexpectedClose(method string, herr *HelperError) {
	if h.intentional.Load() {
		return
	}
	if h.opts.OnNotification != nil {
		params := map[string]any{}
		if herr != nil {
			params["ocuCode"] = herr.OcuCode
			params["message"] = herr.Message
		}
		h.opts.OnNotification(method, params)
	}
}

func classifyReadError(err error) *HelperError {
	if errors.Is(err, ErrProtocol) {
		return newHelperProtocolError("invalid helper frame or message")
	}
	return newHelperUnavailable("helper connection closed")
}

func (h *Helper) controlReadLoop() {
	expectedSeq := uint64(2) // hello response was helper->runtime sequence 1
	for {
		frameType, seq, payload, err := DecodeFrame(h.controlConn)
		if err != nil {
			herr := classifyReadError(err)
			h.terminate(herr)
			h.notifyUnexpectedClose("helper.closed", herr)
			return
		}
		if frameType != FrameTypeControl {
			herr := newHelperProtocolError("unexpected frame type on control pipe")
			h.terminate(herr)
			h.notifyUnexpectedClose("helper.closed", herr)
			return
		}
		if seq != expectedSeq {
			herr := newHelperProtocolError("unexpected control frame sequence")
			h.terminate(herr)
			h.notifyUnexpectedClose("helper.closed", herr)
			return
		}
		expectedSeq++

		kind, id, method, result, params, rpcErr, err := UnmarshalMessage(payload)
		if err != nil {
			herr := newHelperProtocolError("invalid control message")
			h.terminate(herr)
			h.notifyUnexpectedClose("helper.closed", herr)
			return
		}
		switch kind {
		case "response":
			h.handleResponse(id, result, rpcErr)
		case "notification":
			if err := h.handleNotification(method, params); err != nil {
				herr := newHelperProtocolError("invalid control notification params")
				h.terminate(herr)
				h.notifyUnexpectedClose("helper.closed", herr)
				return
			}
		default:
			herr := newHelperProtocolError("unexpected control message kind")
			h.terminate(herr)
			h.notifyUnexpectedClose("helper.closed", herr)
			return
		}
	}
}

func (h *Helper) mediaReadLoop() {
	expectedSeq := uint64(1)
	for {
		frameType, seq, payload, err := DecodeFrame(h.mediaConn)
		if err != nil {
			herr := classifyReadError(err)
			h.terminate(herr)
			if !h.intentional.Load() {
				if h.opts.OnMediaClosed != nil {
					h.opts.OnMediaClosed(err)
				}
				h.notifyUnexpectedClose("media.closed", herr)
			}
			return
		}
		if frameType != FrameTypeMedia && frameType != FrameTypeImage {
			herr := newHelperProtocolError("unexpected frame type on media pipe")
			h.terminate(herr)
			if !h.intentional.Load() {
				if h.opts.OnMediaClosed != nil {
					h.opts.OnMediaClosed(herr)
				}
				h.notifyUnexpectedClose("media.closed", herr)
			}
			return
		}
		if seq != expectedSeq {
			herr := newHelperProtocolError("unexpected media frame sequence")
			h.terminate(herr)
			if !h.intentional.Load() {
				if h.opts.OnMediaClosed != nil {
					h.opts.OnMediaClosed(herr)
				}
				h.notifyUnexpectedClose("media.closed", herr)
			}
			return
		}
		expectedSeq++

		if frameType == FrameTypeImage {
			image, err := DecodeImageSample(payload)
			if err != nil {
				herr := newHelperProtocolError("invalid image sample")
				h.terminate(herr)
				if !h.intentional.Load() {
					if h.opts.OnMediaClosed != nil {
						h.opts.OnMediaClosed(err)
					}
					h.notifyUnexpectedClose("media.closed", herr)
				}
				return
			}
			if h.opts.OnImage != nil {
				h.opts.OnImage(image)
			}
			continue
		}

		sample, err := DecodeSample(payload)
		if err != nil {
			herr := newHelperProtocolError("invalid media sample")
			h.terminate(herr)
			if !h.intentional.Load() {
				if h.opts.OnMediaClosed != nil {
					h.opts.OnMediaClosed(err)
				}
				h.notifyUnexpectedClose("media.closed", herr)
			}
			return
		}
		if h.opts.OnSample != nil {
			// Synchronous, no buffering, no panic recovery by design.
			h.opts.OnSample(sample)
		}
	}
}
