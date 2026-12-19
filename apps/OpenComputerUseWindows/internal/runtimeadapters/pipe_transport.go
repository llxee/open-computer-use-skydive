package runtimeadapters

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultPipeProtocolVersion = "0.1"
	DefaultPipeClientName      = "open-computer-use"
	DefaultPipeMaxFrameBytes   = 64 * 1024
	DefaultPipeDialTimeout     = 5 * time.Second
	DefaultPipeRequestTimeout  = 30 * time.Second
	maxEndpointFileBytes       = 16 * 1024
	pipeNotificationBuffer     = 256
)

// WindowsPipeOptions configures a newline-delimited JSON-RPC client over the
// runtime's Windows named pipe.
type WindowsPipeOptions struct {
	// EndpointPath defaults to %LOCALAPPDATA%\OpenComputerUse\runtime\endpoint.json
	// (or the user cache directory fallback).
	EndpointPath string
	// Role is "controller" or "ui". Defaults to "controller".
	Role string
	// ClientName is sent in hello. Defaults to DefaultPipeClientName.
	ClientName string
	// ProtocolVersion must match the endpoint's wire protocol version ("0.1").
	ProtocolVersion string
	// DialTimeout bounds connect + hello. Defaults to 5s.
	DialTimeout time.Duration
	// RequestTimeout bounds each Call when the caller's context has no earlier
	// deadline. Defaults to 30s; negative disables the additional timeout.
	RequestTimeout time.Duration
	// MaxFrameBytes bounds each inbound/outbound line. Defaults to 64 KiB and
	// must not exceed the runtime's control message limit.
	MaxFrameBytes int
}

// DefaultRuntimeEndpointPath returns the current user's runtime endpoint.json
// path without reading or logging it.
func DefaultRuntimeEndpointPath() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("runtime endpoint directory is unavailable")
		}
		base = cache
	}
	return filepath.Join(base, "OpenComputerUse", "runtime", "endpoint.json"), nil
}

type runtimeEndpointFile struct {
	PipeName        string `json:"pipeName"`
	ProtocolVersion string `json:"protocolVersion"`
	Token           string `json:"token"`
	RuntimePid      int    `json:"runtimePid"`
}

type pipeRPCErrorData struct {
	OcuCode   string         `json:"ocuCode"`
	Retryable bool           `json:"retryable"`
	Outcome   string         `json:"outcome,omitempty"`
	Details   map[string]any `json:"details,omitempty"`
}

type pipeRPCError struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Data    *pipeRPCErrorData `json:"data,omitempty"`
}

func (e *pipeRPCError) ErrorCode() string {
	if e == nil || e.Data == nil {
		return ""
	}
	return e.Data.OcuCode
}

func (e *pipeRPCError) Error() string {
	if e == nil {
		return "runtime rpc error"
	}
	code := e.ErrorCode()
	msg := sanitizePipeText(e.Message, 400)
	if code != "" {
		if msg != "" {
			return "runtime rpc error (" + code + "): " + msg
		}
		return "runtime rpc error (" + code + ")"
	}
	if msg != "" {
		return fmt.Sprintf("runtime rpc error (code %d): %s", e.Code, msg)
	}
	return fmt.Sprintf("runtime rpc error (code %d)", e.Code)
}

type pipeResponse struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *pipeRPCError   `json:"error"`
}

type pipeIncoming struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *pipeRPCError   `json:"error"`
}

// WindowsPipeTransport is a ControlTransport over the runtime named pipe. It
// never logs endpoint tokens or request/response payloads.
type WindowsPipeTransport struct {
	conn          net.Conn
	reader        *bufio.Reader
	maxFrameBytes int
	requestTimout time.Duration

	writeMu sync.Mutex

	mu          sync.Mutex
	nextID      uint64
	pending     map[uint64]chan pipeResponse
	subs        map[uint64]chan Notification
	nextSub     uint64
	closed      bool
	closeErr    error
	done        chan struct{}
	closeOnce   sync.Once
	runtimePid  int
	role        string
	protocolVer string
}

var _ ControlTransport = (*WindowsPipeTransport)(nil)

// DialWindowsPipe reads the owner-only endpoint file, connects to the named
// pipe, authenticates with hello and starts routing notifications/responses.
func DialWindowsPipe(ctx context.Context, opts WindowsPipeOptions) (*WindowsPipeTransport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.EndpointPath == "" {
		p, err := DefaultRuntimeEndpointPath()
		if err != nil {
			return nil, err
		}
		opts.EndpointPath = p
	}
	if opts.Role == "" {
		opts.Role = "controller"
	}
	if opts.Role != "controller" && opts.Role != "ui" {
		return nil, fmt.Errorf("runtime pipe: unsupported role")
	}
	if opts.ClientName == "" {
		opts.ClientName = DefaultPipeClientName
	}
	if !validPipeClientName(opts.ClientName) {
		return nil, fmt.Errorf("runtime pipe: client name is invalid")
	}
	if opts.ProtocolVersion == "" {
		opts.ProtocolVersion = DefaultPipeProtocolVersion
	}
	if opts.ProtocolVersion != DefaultPipeProtocolVersion {
		return nil, fmt.Errorf("runtime pipe: unsupported protocol version")
	}
	if opts.DialTimeout == 0 {
		opts.DialTimeout = DefaultPipeDialTimeout
	}
	if opts.DialTimeout < 0 {
		return nil, fmt.Errorf("runtime pipe: DialTimeout must not be negative")
	}
	if opts.RequestTimeout == 0 {
		opts.RequestTimeout = DefaultPipeRequestTimeout
	}
	if opts.MaxFrameBytes == 0 {
		opts.MaxFrameBytes = DefaultPipeMaxFrameBytes
	}
	if opts.MaxFrameBytes < 256 || opts.MaxFrameBytes > DefaultPipeMaxFrameBytes {
		return nil, fmt.Errorf("runtime pipe: MaxFrameBytes is out of range")
	}
	endpoint, err := readRuntimeEndpoint(opts.EndpointPath)
	if err != nil {
		return nil, err
	}
	if endpoint.ProtocolVersion != opts.ProtocolVersion {
		return nil, fmt.Errorf("runtime pipe: endpoint protocol version does not match client")
	}

	dialCtx, cancel := context.WithTimeout(ctx, opts.DialTimeout)
	defer cancel()
	conn, err := dialNamedPipe(dialCtx, endpoint.PipeName)
	if err != nil {
		return nil, fmt.Errorf("runtime pipe: connect failed: %s", sanitizePipeText(err.Error(), 200))
	}
	readDeadline, hasDeadline := dialCtx.Deadline()
	if hasDeadline {
		_ = conn.SetDeadline(readDeadline)
	}
	reader := bufio.NewReaderSize(conn, 64*1024)

	helloParams := map[string]any{
		"token":           endpoint.Token,
		"role":            opts.Role,
		"clientName":      opts.ClientName,
		"protocolVersion": opts.ProtocolVersion,
	}
	helloReq := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      uint64 `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{JSONRPC: "2.0", ID: 1, Method: "hello", Params: helloParams}
	encoded, err := json.Marshal(helloReq)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: encode hello failed")
	}
	encoded = append(encoded, '\n')
	if len(encoded) > opts.MaxFrameBytes {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello frame is too large")
	}
	if _, err := conn.Write(encoded); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello write failed")
	}
	line, err := readPipeFrame(reader, opts.MaxFrameBytes)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello response failed: %s", sanitizePipeText(err.Error(), 200))
	}
	_ = conn.SetDeadline(time.Time{})
	var helloResp pipeIncoming
	if err := decodeStrictPipeJSON(line, &helloResp); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello response is malformed")
	}
	if helloResp.JSONRPC != "2.0" || helloResp.Method != "" {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello response is malformed")
	}
	helloID, ok := parsePipeID(helloResp.ID)
	if !ok || helloID != 1 {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello response id mismatch")
	}
	if helloResp.Error != nil {
		_ = conn.Close()
		return nil, helloResp.Error
	}
	var helloResult struct {
		ProtocolVersion string `json:"protocolVersion"`
		RuntimePid      int    `json:"runtimePid"`
		Role            string `json:"role"`
	}
	if err := json.Unmarshal(helloResp.Result, &helloResult); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello result is malformed")
	}
	if helloResult.ProtocolVersion != opts.ProtocolVersion || helloResult.Role != opts.Role || helloResult.RuntimePid <= 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("runtime pipe: hello result does not match the requested role/protocol")
	}

	t := &WindowsPipeTransport{
		conn:          conn,
		reader:        reader,
		maxFrameBytes: opts.MaxFrameBytes,
		requestTimout: opts.RequestTimeout,
		nextID:        2,
		pending:       make(map[uint64]chan pipeResponse),
		subs:          make(map[uint64]chan Notification),
		done:          make(chan struct{}),
		runtimePid:    helloResult.RuntimePid,
		role:          helloResult.Role,
		protocolVer:   helloResult.ProtocolVersion,
	}
	go t.readLoop()
	return t, nil
}

func validPipeClientName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func sanitizePipeText(s string, max int) string {
	// Collapse control characters so error strings never emit raw frames.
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

func readRuntimeEndpoint(endpointPath string) (runtimeEndpointFile, error) {
	info, err := os.Stat(endpointPath)
	if err != nil {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint file is unavailable")
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxEndpointFileBytes {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint file metadata is invalid")
	}
	raw, err := os.ReadFile(endpointPath)
	if err != nil || len(raw) == 0 || len(raw) > maxEndpointFileBytes {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint file cannot be read")
	}
	var endpoint runtimeEndpointFile
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint file is not valid JSON")
	}
	if !strings.HasPrefix(endpoint.PipeName, `\\.\pipe\`) || len(endpoint.PipeName) > 512 || sanitizePipeText(endpoint.PipeName, 0) != endpoint.PipeName {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint pipeName is invalid")
	}
	if endpoint.ProtocolVersion == "" || len(endpoint.ProtocolVersion) > 32 {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint protocolVersion is invalid")
	}
	if len(endpoint.Token) < 32 || len(endpoint.Token) > 1024 || strings.ContainsAny(endpoint.Token, "\r\n\x00") {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint token is invalid")
	}
	if endpoint.RuntimePid <= 0 {
		return runtimeEndpointFile{}, fmt.Errorf("runtime pipe: endpoint runtimePid is invalid")
	}
	return endpoint, nil
}

func readPipeFrame(reader *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(buf)+len(chunk) > max {
			return nil, fmt.Errorf("frame exceeds %d bytes", max)
		}
		buf = append(buf, chunk...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(buf) == 0 {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("unterminated frame")
		}
		return nil, err
	}
	if len(buf) == 0 || buf[len(buf)-1] != '\n' {
		return nil, fmt.Errorf("frame is not LF terminated")
	}
	// Drop the terminating LF (and optional CR) for JSON decoding.
	buf = buf[:len(buf)-1]
	if len(buf) > 0 && buf[len(buf)-1] == '\r' {
		buf = buf[:len(buf)-1]
	}
	if len(bytes.Trim(buf, " \t")) == 0 {
		return nil, fmt.Errorf("empty frame")
	}
	return buf, nil
}

func decodeStrictPipeJSON(line []byte, out any) error {
	// Reject trailing JSON values and embedded control characters by using a
	// decoder followed by an EOF check.
	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(out); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("trailing data after JSON value")
	}
	return nil
}

func parsePipeID(raw json.RawMessage) (uint64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' {
		return 0, false
	}
	id, err := strconv.ParseUint(string(trimmed), 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

// RuntimePid returns the authenticated runtime pid from hello.
func (t *WindowsPipeTransport) RuntimePid() int { return t.runtimePid }

// Close closes the pipe and unblocks pending calls/subscriptions.
func (t *WindowsPipeTransport) Close() error {
	var closeErr error
	t.closeOnce.Do(func() {
		t.shutdown(fmt.Errorf("runtime pipe closed"))
		if t.conn != nil {
			closeErr = t.conn.Close()
		}
	})
	return closeErr
}

func (t *WindowsPipeTransport) shutdown(cause error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.closed = true
	if cause != nil {
		t.closeErr = cause
	} else {
		t.closeErr = fmt.Errorf("runtime pipe closed")
	}
	for id, ch := range t.pending {
		close(ch)
		delete(t.pending, id)
	}
	for id, ch := range t.subs {
		close(ch)
		delete(t.subs, id)
	}
	close(t.done)
}

func (t *WindowsPipeTransport) closedError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closeErr != nil {
		return fmt.Errorf("%s", sanitizePipeText(t.closeErr.Error(), 240))
	}
	return fmt.Errorf("runtime pipe closed")
}

func (t *WindowsPipeTransport) readLoop() {
	for {
		line, err := readPipeFrame(t.reader, t.maxFrameBytes)
		if err != nil {
			t.shutdown(err)
			return
		}
		var msg pipeIncoming
		if err := decodeStrictPipeJSON(line, &msg); err != nil {
			t.shutdown(fmt.Errorf("runtime pipe received malformed frame"))
			return
		}
		if msg.JSONRPC != "2.0" {
			t.shutdown(fmt.Errorf("runtime pipe received unsupported JSON-RPC frame"))
			return
		}
		if msg.Method != "" {
			// Server-to-client notification.
			if len(msg.ID) > 0 && !bytes.Equal(bytes.TrimSpace(msg.ID), []byte("null")) {
				t.shutdown(fmt.Errorf("runtime pipe received invalid notification"))
				return
			}
			params := append(json.RawMessage(nil), msg.Params...)
			if len(params) == 0 {
				params = json.RawMessage("null")
			}
			n := Notification{Method: msg.Method, Params: params}
			t.mu.Lock()
			if t.closed {
				t.mu.Unlock()
				return
			}
			for _, ch := range t.subs {
				select {
				case ch <- n:
				default:
					// Keep the latest notification if a subscriber falls behind.
					select {
					case <-ch:
					default:
					}
					select {
					case ch <- n:
					default:
					}
				}
			}
			t.mu.Unlock()
			continue
		}
		id, ok := parsePipeID(msg.ID)
		if !ok {
			t.shutdown(fmt.Errorf("runtime pipe received response with invalid id"))
			return
		}
		resp := pipeResponse{ID: append(json.RawMessage(nil), msg.ID...), Result: append(json.RawMessage(nil), msg.Result...), Error: msg.Error}
		t.mu.Lock()
		ch := t.pending[id]
		if ch != nil {
			delete(t.pending, id)
		}
		if t.closed {
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		if ch != nil {
			// ch is buffered with capacity 1 and has a single waiter.
			ch <- resp
		}
	}
}

// SubscribeNotifications registers a bounded notification subscription. The
// channel closes when ctx is done or the pipe shuts down.
func (t *WindowsPipeTransport) SubscribeNotifications(ctx context.Context) (<-chan Notification, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ch := make(chan Notification, pipeNotificationBuffer)
	t.mu.Lock()
	if t.closed {
		err := t.closedErrorLocked()
		t.mu.Unlock()
		return nil, err
	}
	id := t.nextSub
	t.nextSub++
	t.subs[id] = ch
	t.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
			t.mu.Lock()
			if existing, ok := t.subs[id]; ok {
				delete(t.subs, id)
				close(existing)
			}
			t.mu.Unlock()
		case <-t.done:
		}
	}()
	return ch, nil
}

func (t *WindowsPipeTransport) closedErrorLocked() error {
	if t.closeErr != nil {
		return fmt.Errorf("%s", sanitizePipeText(t.closeErr.Error(), 240))
	}
	return fmt.Errorf("runtime pipe closed")
}

// Call invokes one JSON-RPC method on the runtime controller/ui pipe.
func (t *WindowsPipeTransport) Call(ctx context.Context, method string, params any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(method) == "" {
		return fmt.Errorf("runtime pipe: method is required")
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if t.requestTimout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, t.requestTimout)
		defer cancel()
	}
	id, ch, err := t.registerCall(waitCtx)
	if err != nil {
		return err
	}
	defer t.removePending(id)

	request := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      uint64 `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	encoded, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("runtime pipe: encode request failed")
	}
	if len(encoded)+1 > t.maxFrameBytes {
		return fmt.Errorf("runtime pipe: request frame exceeds %d bytes", t.maxFrameBytes)
	}
	encoded = append(encoded, '\n')
	if len(encoded) > t.maxFrameBytes {
		return fmt.Errorf("runtime pipe: request frame exceeds %d bytes", t.maxFrameBytes)
	}
	t.writeMu.Lock()
	if t.isClosed() {
		t.writeMu.Unlock()
		return t.closedError()
	}
	if deadline, ok := waitCtx.Deadline(); ok {
		_ = t.conn.SetWriteDeadline(deadline)
	}
	_, werr := t.conn.Write(encoded)
	_ = t.conn.SetWriteDeadline(time.Time{})
	t.writeMu.Unlock()
	if werr != nil {
		if waitCtx.Err() != nil {
			return waitCtx.Err()
		}
		return fmt.Errorf("runtime pipe: request write failed")
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			if waitCtx.Err() != nil {
				return waitCtx.Err()
			}
			return t.closedError()
		}
		if resp.Error != nil {
			return resp.Error
		}
		if out == nil {
			return nil
		}
		if rawOut, ok := out.(*json.RawMessage); ok {
			if len(resp.Result) == 0 {
				*rawOut = json.RawMessage("null")
			} else {
				*rawOut = append((*rawOut)[:0], resp.Result...)
			}
			return nil
		}
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("runtime pipe: decode %s result failed", sanitizePipeText(method, 80))
		}
		return nil
	case <-waitCtx.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("runtime pipe: request %s timed out", sanitizePipeText(method, 80))
	}
}

func (t *WindowsPipeTransport) registerCall(ctx context.Context) (uint64, chan pipeResponse, error) {
	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	default:
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return 0, nil, t.closedErrorLocked()
	}
	id := t.nextID
	if id == 0 {
		return 0, nil, fmt.Errorf("runtime pipe: request id space exhausted")
	}
	t.nextID++
	ch := make(chan pipeResponse, 1)
	t.pending[id] = ch
	return id, ch, nil
}

func (t *WindowsPipeTransport) removePending(id uint64) {
	t.mu.Lock()
	delete(t.pending, id)
	t.mu.Unlock()
}

func (t *WindowsPipeTransport) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}
