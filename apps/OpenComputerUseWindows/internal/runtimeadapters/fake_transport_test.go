package runtimeadapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

type fakeCall struct {
	Method string
	Params json.RawMessage
}

type fakeHandler func(ctx context.Context, params json.RawMessage) (any, error)

type fakeTransport struct {
	mu            sync.Mutex
	calls         []fakeCall
	handlers      map[string]fakeHandler
	notifications chan Notification

	subscribeCalls int
	subscribeErr   error
	subscribeNil   bool
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		handlers:      make(map[string]fakeHandler),
		notifications: make(chan Notification, 64),
	}
}

func (f *fakeTransport) handle(method string, fn fakeHandler) {
	f.mu.Lock()
	f.handlers[method] = fn
	f.mu.Unlock()
}

func (f *fakeTransport) Call(ctx context.Context, method string, params any, out any) error {
	if ctx != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{Method: method, Params: raw})
	fn := f.handlers[method]
	f.mu.Unlock()
	if fn == nil {
		return fmt.Errorf("fake transport: no handler for %s", method)
	}
	result, err := fn(ctx, raw)
	if err != nil {
		return err
	}
	if out == nil || result == nil {
		return nil
	}
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (f *fakeTransport) SubscribeNotifications(ctx context.Context) (<-chan Notification, error) {
	f.mu.Lock()
	f.subscribeCalls++
	err := f.subscribeErr
	nilCh := f.subscribeNil
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if nilCh {
		return nil, nil
	}
	return f.notifications, nil
}

func (f *fakeTransport) emit(n Notification) {
	f.notifications <- n
}

func (f *fakeTransport) callsSnapshot() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func (f *fakeTransport) callsFor(method string) []fakeCall {
	all := f.callsSnapshot()
	out := make([]fakeCall, 0, len(all))
	for _, c := range all {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeTransport) subscribeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.subscribeCalls
}

// decodeRawObject decodes raw JSON into a map using json.Number for numbers.
func decodeRawObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		t.Fatalf("empty JSON params")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode params %s: %v", string(trimmed), err)
	}
	return out
}

func jsonNumberString(t *testing.T, v any) string {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("value %v (%T) is not a json.Number", v, v)
	}
	return n.String()
}

func waitRuntimeEvent(t *testing.T, ch <-chan agentbackend.RuntimeEvent, timeout time.Duration, match func(agentbackend.RuntimeEvent) bool) agentbackend.RuntimeEvent {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed before matching event")
			}
			if match == nil || match(ev) {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for runtime event")
		}
	}
}

func waitClosedEventChannel(t *testing.T, ch <-chan agentbackend.RuntimeEvent, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for event channel to close")
		}
	}
}

func assertJSONDoesNotContain(t *testing.T, label string, value any, forbidden ...string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %s: %v", label, err)
	}
	text := string(raw)
	for _, needle := range forbidden {
		if needle == "" {
			continue
		}
		if bytes.Contains([]byte(text), []byte(needle)) {
			t.Fatalf("%s leaked forbidden value %q: %s", label, needle, text)
		}
	}
}

type codedTestError struct {
	code string
	msg  string
}

func (e *codedTestError) Error() string {
	if e.msg != "" {
		return e.code + ": " + e.msg
	}
	return e.code
}

func (e *codedTestError) ErrorCode() string { return e.code }

var errFakeBoom = errors.New("fake boom")
