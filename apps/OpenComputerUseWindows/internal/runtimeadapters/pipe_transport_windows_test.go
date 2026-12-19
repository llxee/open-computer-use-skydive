//go:build windows

package runtimeadapters

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

type fakePipeServer struct {
	ln       net.Listener
	pipeName string
	token    string
	done     chan struct{}
	mu       sync.Mutex
	gotHello map[string]any
	serveErr error
}

func startFakePipeServer(t *testing.T, token string) *fakePipeServer {
	t.Helper()
	pipeName := fmt.Sprintf(`\\.\pipe\ocu-agent-pipe-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	ln, err := winio.ListenPipe(pipeName, &winio.PipeConfig{InputBufferSize: 64 * 1024, OutputBufferSize: 64 * 1024})
	if err != nil {
		t.Fatalf("ListenPipe: %v", err)
	}
	s := &fakePipeServer{ln: ln, pipeName: pipeName, token: token, done: make(chan struct{})}
	go s.serve()
	t.Cleanup(func() {
		_ = ln.Close()
		select {
		case <-s.done:
		case <-time.After(3 * time.Second):
		}
	})
	return s
}

func (s *fakePipeServer) serve() {
	defer close(s.done)
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	reader := bufio.NewReaderSize(conn, 64*1024)
	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = conn.Write(append(b, '\n'))
		return err
	}
	readObj := func() (map[string]json.RawMessage, error) {
		line, err := readPipeFrame(reader, DefaultPipeMaxFrameBytes)
		if err != nil {
			return nil, err
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(line, &obj); err != nil {
			return nil, err
		}
		return obj, nil
	}
	hello, err := readObj()
	if err != nil {
		s.mu.Lock()
		s.serveErr = fmt.Errorf("read hello: %w", err)
		s.mu.Unlock()
		return
	}
	var helloMethod string
	_ = json.Unmarshal(hello["method"], &helloMethod)
	var helloID json.RawMessage
	if raw, ok := hello["id"]; ok {
		helloID = raw
	} else {
		helloID = json.RawMessage("1")
	}
	var helloParams map[string]any
	_ = json.Unmarshal(hello["params"], &helloParams)
	s.mu.Lock()
	s.gotHello = helloParams
	s.mu.Unlock()
	if helloMethod != "hello" || helloParams["token"] != s.token {
		_ = write(map[string]any{
			"jsonrpc": "2.0", "id": helloID,
			"error": map[string]any{"code": -32602, "message": "bad hello", "data": map[string]any{"ocuCode": "protocol/invalid_params", "retryable": false}},
		})
		return
	}
	if err := write(map[string]any{
		"jsonrpc": "2.0", "id": helloID,
		"result": map[string]any{"protocolVersion": "0.1", "runtimePid": 4242, "role": "controller"},
	}); err != nil {
		return
	}
	for {
		req, err := readObj()
		if err != nil {
			return
		}
		var method string
		_ = json.Unmarshal(req["method"], &method)
		id := req["id"]
		var params map[string]any
		_ = json.Unmarshal(req["params"], &params)
		switch method {
		case "test.echo":
			_ = write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"value": params["value"], "n": 7}})
		case "test.emit":
			if err := write(map[string]any{
				"jsonrpc": "2.0", "method": "notifications/test.event",
				"params": map[string]any{"actionId": "runtime:0", "kind": "ok"},
			}); err != nil {
				return
			}
			_ = write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"ok": true}})
		case "test.error":
			_ = write(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"error": map[string]any{
					"code": -32000, "message": "action denied",
					"data": map[string]any{"ocuCode": "safety/denied", "retryable": false},
				},
			})
		default:
			_ = write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"ok": true}})
		}
	}
}

func writeEndpointFile(t *testing.T, pipeName, token string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "endpoint.json")
	data, err := json.Marshal(map[string]any{
		"pipeName": pipeName, "protocolVersion": "0.1", "token": token, "runtimePid": 4242,
	})
	if err != nil {
		t.Fatalf("marshal endpoint: %v", err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatalf("write endpoint: %v", err)
	}
	return p
}

func TestWindowsPipeTransportCallSubscribeAndErrors(t *testing.T) {
	token := strings.Repeat("t", 43)
	server := startFakePipeServer(t, token)
	endpoint := writeEndpointFile(t, server.pipeName, token)

	ctx := context.Background()
	tr, err := DialWindowsPipe(ctx, WindowsPipeOptions{
		EndpointPath:    endpoint,
		Role:            "controller",
		ClientName:      "pipe-test",
		ProtocolVersion: "0.1",
		DialTimeout:     5 * time.Second,
		RequestTimeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("DialWindowsPipe: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	if tr.RuntimePid() != 4242 {
		t.Fatalf("RuntimePid = %d", tr.RuntimePid())
	}
	server.mu.Lock()
	gotHello := server.gotHello
	server.mu.Unlock()
	if gotHello["role"] != "controller" || gotHello["clientName"] != "pipe-test" || gotHello["protocolVersion"] != "0.1" || gotHello["token"] != token {
		t.Fatalf("hello params = %#v", gotHello)
	}

	subCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	notifications, err := tr.SubscribeNotifications(subCtx)
	if err != nil {
		t.Fatalf("SubscribeNotifications: %v", err)
	}

	var echo map[string]any
	if err := tr.Call(ctx, "test.echo", map[string]any{"value": "hi"}, &echo); err != nil {
		t.Fatalf("Call echo: %v", err)
	}
	if echo["value"] != "hi" || echo["n"] != float64(7) {
		t.Fatalf("echo result = %#v", echo)
	}

	var rawResult json.RawMessage
	if err := tr.Call(ctx, "test.emit", map[string]any{}, &rawResult); err != nil {
		t.Fatalf("Call emit: %v", err)
	}
	if len(rawResult) == 0 || !strings.Contains(string(rawResult), "true") {
		t.Fatalf("raw result = %s", rawResult)
	}
	select {
	case n := <-notifications:
		if n.Method != "notifications/test.event" {
			t.Fatalf("notification method = %q", n.Method)
		}
		var params map[string]any
		if err := json.Unmarshal(n.Params, &params); err != nil || params["actionId"] != "runtime:0" || params["kind"] != "ok" {
			t.Fatalf("notification params = %s err=%v", n.Params, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for notification")
	}

	var ignored map[string]any
	err = tr.Call(ctx, "test.error", map[string]any{}, &ignored)
	if err == nil {
		t.Fatal("expected rpc error")
	}
	var coded interface{ ErrorCode() string }
	if !errors.As(err, &coded) || coded.ErrorCode() != "safety/denied" {
		t.Fatalf("rpc error = %v", err)
	}
	if !strings.Contains(err.Error(), "action denied") {
		t.Fatalf("rpc error missing message: %v", err)
	}

	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := tr.Call(ctx, "test.echo", map[string]any{}, &echo); err == nil {
		t.Fatal("Call after Close must fail")
	}
	select {
	case _, ok := <-notifications:
		_ = ok
	case <-time.After(2 * time.Second):
		t.Fatal("notification channel was not closed on transport close")
	}
}

func TestWindowsPipeEndpointValidationAndBadHello(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}
	badEndpointCases := []string{
		`{"pipeName":"C:\\bad\\pipe","protocolVersion":"0.1","token":"` + strings.Repeat("a", 43) + `","runtimePid":1}`,
		`{"pipeName":"\\\\.\\pipe\\x","protocolVersion":"0.1","token":"short","runtimePid":1}`,
		`{"pipeName":"\\\\.\\pipe\\x","protocolVersion":"0.1","token":"` + strings.Repeat("a", 43) + `","runtimePid":0}`,
		`not json`,
	}
	for i, content := range badEndpointCases {
		p := write(fmt.Sprintf("bad-%d.json", i), content)
		if _, err := DialWindowsPipe(context.Background(), WindowsPipeOptions{EndpointPath: p}); err == nil {
			t.Fatalf("bad endpoint case %d accepted", i)
		}
	}

	token := strings.Repeat("z", 43)
	server := startFakePipeServer(t, "different-"+token)
	endpoint := writeEndpointFile(t, server.pipeName, token)
	_, err := DialWindowsPipe(context.Background(), WindowsPipeOptions{EndpointPath: endpoint, DialTimeout: 3 * time.Second})
	if err == nil {
		t.Fatal("expected hello authentication failure")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("dial error leaked token: %v", err)
	}
}
