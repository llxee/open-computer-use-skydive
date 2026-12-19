package helperipc

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMarshalRequestRoundTrip(t *testing.T) {
	data, err := MarshalRequest(7, "health.ping", map[string]any{"nonce": "abc"})
	if err != nil {
		t.Fatalf("MarshalRequest: %v", err)
	}
	if !strings.Contains(string(data), `"id":7`) || !strings.Contains(string(data), `"method":"health.ping"`) {
		t.Fatalf("unexpected request JSON: %s", data)
	}
	kind, id, method, result, params, rpcErr, err := UnmarshalMessage(data)
	if err != nil {
		t.Fatalf("UnmarshalMessage: %v", err)
	}
	if kind != "request" || id != 7 || method != "health.ping" || result != nil || rpcErr != nil {
		t.Fatalf("decoded kind=%q id=%d method=%q result=%v err=%v", kind, id, method, result, rpcErr)
	}
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil || p["nonce"] != "abc" {
		t.Fatalf("params = %s (%v)", params, err)
	}

	// nil params encodes as an empty object.
	nilParams, err := MarshalRequest(1, "capture.stop", nil)
	if err != nil {
		t.Fatalf("MarshalRequest nil params: %v", err)
	}
	if !strings.Contains(string(nilParams), `"params":{}`) {
		t.Fatalf("nil params JSON = %s, want empty object", nilParams)
	}
}

func TestMarshalRequestErrors(t *testing.T) {
	if _, err := MarshalRequest(0, "x", nil); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrInvalidRPC) {
		t.Fatalf("zero id err = %v", err)
	}
	if _, err := MarshalRequest(1, "", nil); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrInvalidRPC) {
		t.Fatalf("empty method err = %v", err)
	}
	if _, err := MarshalRequest(1, "x", map[string]any{"bad": make(chan int)}); err == nil || !errors.Is(err, ErrProtocol) {
		t.Fatalf("unencodable params err = %v", err)
	}
	big := map[string]any{"blob": strings.Repeat("a", MaxControlPayloadBytes)}
	if _, err := MarshalRequest(1, "x", big); !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized request err = %v", err)
	}
}

func TestMarshalNotification(t *testing.T) {
	data, err := MarshalNotification("capture.interrupted", map[string]any{"reason": "locked"})
	if err != nil {
		t.Fatalf("MarshalNotification: %v", err)
	}
	kind, id, method, result, params, rpcErr, err := UnmarshalMessage(data)
	if err != nil {
		t.Fatalf("UnmarshalMessage: %v", err)
	}
	if kind != "notification" || id != 0 || method != "capture.interrupted" || result != nil || rpcErr != nil {
		t.Fatalf("decoded notification kind=%q id=%d method=%q result=%v err=%v", kind, id, method, result, rpcErr)
	}
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil || p["reason"] != "locked" {
		t.Fatalf("params = %s (%v)", params, err)
	}
	if _, err := MarshalNotification("", nil); err == nil {
		t.Fatal("empty notification method should fail")
	}
}

func TestUnmarshalResponse(t *testing.T) {
	id, result, rpcErr, err := UnmarshalResponse([]byte(`{"id":1,"result":{"ok":true}}`))
	if err != nil {
		t.Fatalf("UnmarshalResponse result: %v", err)
	}
	if id != 1 || rpcErr != nil || !bytes.Equal(result, []byte(`{"ok":true}`)) {
		t.Fatalf("got id=%d result=%s rpcErr=%v", id, result, rpcErr)
	}

	id, result, rpcErr, err = UnmarshalResponse([]byte(`{"id":2,"error":{"ocuCode":"helper/unavailable","message":"gone","details":{"retry":true}}}`))
	if err != nil {
		t.Fatalf("UnmarshalResponse error: %v", err)
	}
	if id != 2 || result != nil || rpcErr == nil || rpcErr.OcuCode != "helper/unavailable" || rpcErr.Message != "gone" {
		t.Fatalf("got id=%d result=%v rpcErr=%+v", id, result, rpcErr)
	}
	if rpcErr.Details["retry"] != true {
		t.Fatalf("details = %#v", rpcErr.Details)
	}

	// Non-response messages are rejected by UnmarshalResponse.
	if _, _, _, err := UnmarshalResponse([]byte(`{"id":1,"method":"hello","params":{}}`)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("request as response err = %v", err)
	}
	if _, _, _, err := UnmarshalResponse([]byte(`{"method":"capture.interrupted","params":{}}`)); !errors.Is(err, ErrProtocol) {
		t.Fatalf("notification as response err = %v", err)
	}
}

func TestUnmarshalMessageStrictness(t *testing.T) {
	validCases := []struct {
		name       string
		data       []byte
		wantKind   string
		wantID     uint64
		wantMethod string
	}{
		{
			name:       "request",
			data:       []byte(`{"id":1,"method":"hello","params":{"token":"x"}}`),
			wantKind:   "request",
			wantID:     1,
			wantMethod: "hello",
		},
		{
			name:     "response result",
			data:     []byte(`{"id":2,"result":{}}`),
			wantKind: "response",
			wantID:   2,
		},
		{
			name:     "response error",
			data:     []byte(`{"id":3,"error":{"ocuCode":"helper/unavailable","message":"down"}}`),
			wantKind: "response",
			wantID:   3,
		},
		{
			name:       "notification",
			data:       []byte(`{"method":"capture.interrupted","params":{"reason":"locked"}}`),
			wantKind:   "notification",
			wantMethod: "capture.interrupted",
		},
		{
			name:       "notification without params",
			data:       []byte(`{"method":"log.event"}`),
			wantKind:   "notification",
			wantMethod: "log.event",
		},
		{
			name:     "unknown fields ignored",
			data:     []byte(`{"id":4,"result":{"ok":true},"extra":1}`),
			wantKind: "response",
			wantID:   4,
		},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			kind, id, method, _, _, _, err := UnmarshalMessage(tc.data)
			if err != nil {
				t.Fatalf("UnmarshalMessage: %v", err)
			}
			if kind != tc.wantKind || id != tc.wantID || method != tc.wantMethod {
				t.Fatalf("got kind=%q id=%d method=%q, want %q %d %q", kind, id, method, tc.wantKind, tc.wantID, tc.wantMethod)
			}
		})
	}

	invalidCases := []struct {
		name string
		data []byte
	}{
		{"empty", []byte("")},
		{"whitespace only", []byte("   \n\t")},
		{"top-level array", []byte(`[]`)},
		{"top-level null", []byte(`null`)},
		{"invalid utf8", []byte("{\"method\":\"x\",\"params\":{\"v\":\"\xff\"}}")},
		{"utf8 bom", append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"id":1,"result":{}}`)...)},
		{"trailing garbage", []byte(`{"id":1,"result":{}} {}`)},
		{"malformed json", []byte(`{"id":1,"result":`)},
		{"id zero", []byte(`{"id":0,"result":{}}`)},
		{"id string", []byte(`{"id":"1","result":{}}`)},
		{"id null no method", []byte(`{"id":null,"result":{}}`)},
		{"request empty method", []byte(`{"id":1,"method":"","params":{}}`)},
		{"request with result", []byte(`{"id":1,"method":"hello","result":{}}`)},
		{"request with error", []byte(`{"id":1,"method":"hello","error":{"ocuCode":"x"}}`)},
		{"request params array", []byte(`{"id":1,"method":"hello","params":[]}`)},
		{"request params null", []byte(`{"id":1,"method":"hello","params":null}`)},
		{"request params string", []byte(`{"id":1,"method":"hello","params":"x"}`)},
		{"response both result and error", []byte(`{"id":1,"result":{},"error":{"ocuCode":"x"}}`)},
		{"response neither", []byte(`{"id":1}`)},
		{"response result null", []byte(`{"id":1,"result":null}`)},
		{"response result array", []byte(`{"id":1,"result":[]}`)},
		{"response result string", []byte(`{"id":1,"result":"x"}`)},
		{"response error null", []byte(`{"id":1,"error":null}`)},
		{"response error array", []byte(`{"id":1,"error":[]}`)},
		{"response error missing ocuCode", []byte(`{"id":1,"error":{"message":"x"}}`)},
		{"response error wrong ocuCode type", []byte(`{"id":1,"error":{"ocuCode":1}}`)},
		{"notification with result", []byte(`{"method":"x","result":{}}`)},
		{"notification with error", []byte(`{"method":"x","error":{"ocuCode":"x"}}`)},
		{"notification empty method", []byte(`{"method":"","params":{}}`)},
		{"notification params array", []byte(`{"method":"x","params":[]}`)},
		{"notification params null", []byte(`{"method":"x","params":null}`)},
		{"no id and no method", []byte(`{"result":{}}`)},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, _, _, _, err := UnmarshalMessage(tc.data)
			if err == nil {
				t.Fatalf("UnmarshalMessage succeeded for %q, want error", tc.data)
			}
			if !errors.Is(err, ErrProtocol) {
				t.Fatalf("error %v does not wrap ErrProtocol", err)
			}
		})
	}
}

func TestRPCErrorAndHelperErrorMapping(t *testing.T) {
	rpcErr := &RPCError{OcuCode: CodeHelperUnavailable, Message: "down", Details: map[string]any{"k": "v"}}
	if got := rpcErr.Error(); !strings.Contains(got, CodeHelperUnavailable) || !strings.Contains(got, "down") {
		t.Fatalf("RPCError.Error() = %q", got)
	}
	if got := (&RPCError{}).Error(); got == "" {
		t.Fatal("empty RPCError.Error() should be non-empty")
	}

	he := helperErrorFromRPC(rpcErr)
	if he.OcuCode != CodeHelperUnavailable || !he.Retryable || he.Message != "down" {
		t.Fatalf("mapped unavailable = %+v", he)
	}
	if he.Details["k"] != "v" {
		t.Fatalf("details not copied: %#v", he.Details)
	}

	cases := []struct {
		code      string
		retryable bool
	}{
		{CodeHelperUnavailable, true},
		{CodeHelperUnresponsive, true},
		{CodeHelperVersionMismatch, false},
		{CodeHelperUnsupported, false},
		{CodeHelperProtocolError, false},
		{"other/code", false},
	}
	for _, tc := range cases {
		mapped := helperErrorFromRPC(&RPCError{OcuCode: tc.code, Message: "m"})
		if mapped.OcuCode != tc.code || mapped.Retryable != tc.retryable {
			t.Fatalf("code %q mapped to %+v, want retryable=%v", tc.code, mapped, tc.retryable)
		}
	}

	var err error = he
	var target *HelperError
	if !errors.As(err, &target) || target.OcuCode != CodeHelperUnavailable {
		t.Fatalf("errors.As HelperError failed: %v", err)
	}
	if got := he.Error(); !strings.Contains(got, CodeHelperUnavailable) || !strings.Contains(got, "down") {
		t.Fatalf("HelperError.Error() = %q", got)
	}
}
