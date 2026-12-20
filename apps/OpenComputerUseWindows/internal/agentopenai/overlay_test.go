package agentopenai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func TestChatToolsExposeShowOverlayStrictSchema(t *testing.T) {
	var overlayTool *chatTool
	for i := range chatTools() {
		tool := chatTools()[i]
		if tool.Function.Name == "show_overlay" {
			overlayTool = &tool
		}
	}
	if overlayTool == nil {
		t.Fatal("show_overlay tool not exposed")
	}
	params := overlayTool.Function.Parameters
	if params["additionalProperties"] != false {
		t.Fatalf("show_overlay schema must be closed: %+v", params)
	}
	props := params["properties"].(map[string]any)
	clearProp, ok := props["clear"].(map[string]any)
	if !ok || clearProp["type"] != "boolean" {
		t.Fatalf("clear schema missing or not boolean: %+v", props["clear"])
	}
	anyOf, ok := params["anyOf"].([]any)
	if !ok {
		t.Fatalf("show_overlay schema missing anyOf: %+v", params)
	}
	hasClearRequired := false
	for _, entry := range anyOf {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		required, _ := obj["required"].([]string)
		for _, field := range required {
			if field == "clear" {
				hasClearRequired = true
			}
		}
	}
	if !hasClearRequired {
		t.Fatalf("show_overlay anyOf must allow clear: %+v", anyOf)
	}
	message := props["message"].(map[string]any)
	messageProps := message["properties"].(map[string]any)
	if messageProps["text"] == nil || messageProps["severity"] == nil || messageProps["ttlMs"] == nil {
		t.Fatalf("message schema incomplete: %+v", message)
	}
	if message["additionalProperties"] != false {
		t.Fatalf("message schema must be closed: %+v", message)
	}
	graphics := props["graphics"].(map[string]any)
	if graphics["maxItems"] != agentbackend.OverlayMaxGraphics {
		t.Fatalf("graphics maxItems = %v", graphics["maxItems"])
	}
	items := graphics["items"].(map[string]any)
	if items["additionalProperties"] != false {
		t.Fatalf("graphics item schema must be closed: %+v", items)
	}
}

func TestParseToolCallShowOverlayValid(t *testing.T) {
	args := json.RawMessage(`{
		"message":{"text":"Click the search button","severity":"notice","ttlMs":3000},
		"graphics":[
			{"kind":"arrow","anchor":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"label":"here"},
			{"kind":"rect","anchor":{"kind":"windowPoint","x":120,"y":240,"x2":400,"y2":500}}
		]
	}`)
	turn, err := parseToolCall("show_overlay", args)
	if err != nil {
		t.Fatalf("parseToolCall: %v", err)
	}
	if turn.Overlay == nil || turn.Overlay.Message == nil {
		t.Fatalf("overlay missing: %+v", turn)
	}
	if turn.Overlay.Message.Text != "Click the search button" || turn.Overlay.Message.Severity != agentbackend.OverlaySeverityNotice || turn.Overlay.Message.TTLMs != 3000 {
		t.Fatalf("message = %+v", turn.Overlay.Message)
	}
	if len(turn.Overlay.Graphics) != 2 {
		t.Fatalf("graphics = %+v", turn.Overlay.Graphics)
	}
	if turn.Overlay.Graphics[0].TTLMs != agentbackend.OverlayDefaultTTLMs || turn.Overlay.Graphics[0].Anchor == nil || *turn.Overlay.Graphics[0].Anchor.ElementIndex != 2 {
		t.Fatalf("graphic[0] = %+v", turn.Overlay.Graphics[0])
	}
	if turn.Overlay.Graphics[1].Anchor == nil || *turn.Overlay.Graphics[1].Anchor.X != 120 || *turn.Overlay.Graphics[1].Anchor.X2 != 400 {
		t.Fatalf("graphic[1] = %+v", turn.Overlay.Graphics[1])
	}

	// Alias name "overlay" is accepted as well.
	alias, err := parseToolCall("overlay", json.RawMessage(`{"message":{"text":"hi"}}`))
	if err != nil || alias.Overlay == nil {
		t.Fatalf("overlay alias failed: %+v err=%v", alias, err)
	}
	if alias.Overlay.Clear {
		t.Fatalf("overlay alias without clear must keep clear=false: %+v", alias.Overlay)
	}

	// Clear without body parses to a normalized clear overlay message.
	cleared, err := parseToolCall("show_overlay", json.RawMessage(`{"clear":true}`))
	if err != nil {
		t.Fatalf("parseToolCall(clear): %v", err)
	}
	if cleared.Overlay == nil || !cleared.Overlay.Clear || cleared.Overlay.Message != nil || len(cleared.Overlay.Graphics) != 0 {
		t.Fatalf("cleared overlay = %+v", cleared.Overlay)
	}

	// Explicit clear:false keeps the existing body behavior.
	withFalse, err := parseToolCall("show_overlay", json.RawMessage(`{"clear":false,"message":{"text":"hi"}}`))
	if err != nil || withFalse.Overlay == nil || withFalse.Overlay.Clear || withFalse.Overlay.Message == nil {
		t.Fatalf("clear:false overlay = %+v err=%v", withFalse.Overlay, err)
	}
}

func TestParseToolCallShowOverlayRejectsStrictViolations(t *testing.T) {
	tooMany := make([]map[string]any, agentbackend.OverlayMaxGraphics+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"kind": "rect", "anchor": map[string]any{"kind": "windowPoint", "x": 1, "y": 1}}
	}
	manyRaw, _ := json.Marshal(map[string]any{"graphics": tooMany})
	cases := []struct {
		name string
		args string
	}{
		{"missing body", `{}`},
		{"clear false without body", `{"clear":false}`},
		{"clear wrong type", `{"clear":"true"}`},
		{"clear with message", `{"clear":true,"message":{"text":"hi"}}`},
		{"clear with graphics", `{"clear":true,"graphics":[{"kind":"rect","anchor":{"kind":"windowPoint","x":1,"y":1}}]}`},
		{"unknown top field", `{"message":{"text":"hi"},"extra":true}`},
		{"unknown message field", `{"message":{"text":"hi","html":"<b>x</b>"}}`},
		{"empty text", `{"message":{"text":"   "}}`},
		{"too long text", `{"message":{"text":"` + strings.Repeat("x", agentbackend.OverlayMaxTextRunes+1) + `"}}`},
		{"bad severity", `{"message":{"text":"hi","severity":"critical"}}`},
		{"ttl out of range", `{"message":{"text":"hi","ttlMs":10}}`},
		{"ttl wrong type", `{"message":{"text":"hi","ttlMs":"1000"}}`},
		{"bad graphic kind", `{"graphics":[{"kind":"html"}]}`},
		{"label graphic missing label", `{"graphics":[{"kind":"label"}]}`},
		{"bad anchor kind", `{"graphics":[{"kind":"rect","anchor":{"kind":"screen","x":1,"y":1}}]}`},
		{"coord out of range", `{"graphics":[{"kind":"rect","anchor":{"kind":"windowPoint","x":40000,"y":1}}]}`},
		{"element missing index", `{"graphics":[{"kind":"rect","anchor":{"kind":"element","snapshotId":"snap_1"}}]}`},
		{"element with coords", `{"graphics":[{"kind":"rect","anchor":{"kind":"element","snapshotId":"snap_1","elementIndex":1,"x":1,"y":1}}]}`},
		{"unknown graphic field", `{"graphics":[{"kind":"rect","url":"https://example.com"}]}`},
		{"too many graphics", string(manyRaw)},
		{"trailing json", `{"message":{"text":"hi"}} {}`},
	}
	for _, tc := range cases {
		if _, err := parseToolCall("show_overlay", json.RawMessage(tc.args)); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}
}

func TestMalformedToolCallBecomesToolError(t *testing.T) {
	cases := []struct {
		name string
		args string
	}{
		{"arguments not a JSON object", `{"message":`},
		{"invalid show_overlay payload", `{"message":{"text":"hi"},"extra":true}`},
	}
	for _, tc := range cases {
		raw, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []any{map[string]any{
						"id":   "call_bad",
						"type": "function",
						"function": map[string]any{
							"name":      "show_overlay",
							"arguments": tc.args,
						},
					}},
				},
			}},
		})
		if err != nil {
			t.Fatalf("%s: marshal: %v", tc.name, err)
		}
		turn, _, err := parseChatResponse(raw, "sk-test-secret-123")
		if err != nil {
			t.Fatalf("%s: unexpected provider error: %v", tc.name, err)
		}
		if turn.ToolError == nil || turn.ToolError.Tool != "show_overlay" || turn.ToolError.Message == "" {
			t.Fatalf("%s: tool error = %+v", tc.name, turn.ToolError)
		}
		if turn.Action != nil || turn.Overlay != nil || turn.FinalAnswer != "" {
			t.Fatalf("%s: tool error turn also carried a decision: %+v", tc.name, turn)
		}
		if strings.Contains(turn.ToolError.Message, "sk-test-secret-123") {
			t.Fatalf("%s: tool error leaked the credential", tc.name)
		}
	}
}

func TestGenerateStreamMalformedOverlayArgumentsBecomesToolError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_bad","type":"function","function":{"name":"show_overlay","arguments":"{\"message\":{\"text\":\"hi\"},"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"extra\":true}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		}
		for _, chunk := range chunks {
			_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	prov, err := New(Config{Endpoint: server.URL, SessionID: "stream-tool-error"})
	if err != nil {
		t.Fatal(err)
	}
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "show instructions",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.ToolError == nil || turn.ToolError.Tool != "show_overlay" || turn.ToolError.Message == "" {
		t.Fatalf("tool error = %+v", turn.ToolError)
	}
	if turn.Usage == nil || turn.Usage.InputTokens != 10 || turn.Usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", turn.Usage)
	}
	if turn.Timing == nil || !turn.Timing.Streamed {
		t.Fatalf("timing = %+v", turn.Timing)
	}
}

func TestOverlayClearPromptAndContextRendering(t *testing.T) {
	if !strings.Contains(systemProtocolPrompt, "clear:true") {
		t.Fatal("system prompt must mention clear:true")
	}
	if !strings.Contains(systemProtocolPrompt, "clear the displayed model overlay") {
		t.Fatal("system prompt must explain clear:true clears the displayed model overlay")
	}
	if !strings.Contains(systemProtocolPrompt, "NOT that the user read") {
		t.Fatal("system prompt must keep the no-read/agreement rule for overlays")
	}
	cleared := agentbackend.OverlayClearedResult(1)
	messages, err := buildMessages(agentbackend.ProviderRequest{
		Input: "cleared overlay",
		Context: []agentbackend.ContextItem{{
			Kind:          agentbackend.ContextOverlayResult,
			OverlayResult: &cleared,
		}},
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	if len(messages) < 2 {
		t.Fatalf("messages = %+v", messages)
	}
	userText, ok := messages[1].Content.(string)
	if !ok {
		t.Fatalf("user content type = %T", messages[1].Content)
	}
	for _, want := range []string{"overlay_result", "status=cleared", "delivery=delivered", "delivered=1", "does not confirm"} {
		if !strings.Contains(userText, want) {
			t.Fatalf("overlay_result context missing %q: %s", want, userText)
		}
	}
}

func TestParseToolCallShowOverlayClearRejectsNullAndEmptyBodyFields(t *testing.T) {
	// Valid clear remains unchanged.
	cleared, err := parseToolCall("show_overlay", json.RawMessage(`{"clear":true}`))
	if err != nil {
		t.Fatalf("parseToolCall(valid clear): %v", err)
	}
	if cleared.Overlay == nil || !cleared.Overlay.Clear || cleared.Overlay.Message != nil || len(cleared.Overlay.Graphics) != 0 {
		t.Fatalf("valid clear overlay = %+v", cleared.Overlay)
	}

	invalid := []struct {
		name string
		args string
	}{
		{"clear with null message", `{"clear":true,"message":null}`},
		{"clear with null graphics", `{"clear":true,"graphics":null}`},
		{"clear with null message and graphics", `{"clear":true,"message":null,"graphics":null}`},
		{"clear with empty message object", `{"clear":true,"message":{}}`},
		{"clear with empty message text", `{"clear":true,"message":{"text":""}}`},
		{"clear with empty graphics array", `{"clear":true,"graphics":[]}`},
		{"clear with null graphics item", `{"clear":true,"graphics":[null]}`},
	}
	for _, tc := range invalid {
		if _, err := parseToolCall("show_overlay", json.RawMessage(tc.args)); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}
}

func TestShowOverlaySchemaExposesOptionalIdentityFields(t *testing.T) {
	var overlayTool *chatTool
	for i := range chatTools() {
		tool := chatTools()[i]
		if tool.Function.Name == "show_overlay" {
			overlayTool = &tool
		}
	}
	if overlayTool == nil {
		t.Fatal("show_overlay tool not exposed")
	}
	params := overlayTool.Function.Parameters
	if params["additionalProperties"] != false {
		t.Fatalf("show_overlay schema must stay closed: %+v", params)
	}
	props := params["properties"].(map[string]any)
	idProp, ok := props["id"].(map[string]any)
	if !ok || idProp["type"] != "string" || idProp["minLength"] != 1 || idProp["maxLength"] != agentbackend.OverlayMaxMessageIDChars {
		t.Fatalf("id schema incomplete: %+v", props["id"])
	}
	if idProp["pattern"] == nil || !strings.Contains(idProp["description"].(string), "ovl-") {
		t.Fatalf("id schema missing pattern/reserved prefix description: %+v", idProp)
	}
	revProp, ok := props["revision"].(map[string]any)
	if !ok || revProp["type"] != "integer" || revProp["minimum"] != 1 || revProp["maximum"] != agentbackend.OverlayMaxRevision {
		t.Fatalf("revision schema incomplete: %+v", props["revision"])
	}
	if !strings.Contains(revProp["description"].(string), "id") {
		t.Fatalf("revision schema must document id dependency: %+v", revProp)
	}
	keyProp, ok := props["idempotencyKey"].(map[string]any)
	if !ok || keyProp["type"] != "string" || keyProp["minLength"] != 1 || keyProp["maxLength"] != agentbackend.OverlayMaxIdempotencyKeyChars {
		t.Fatalf("idempotencyKey schema incomplete: %+v", props["idempotencyKey"])
	}
	if keyProp["pattern"] == nil || keyProp["description"] == nil {
		t.Fatalf("idempotencyKey schema missing pattern/description: %+v", keyProp)
	}
	anyOf, ok := params["anyOf"].([]any)
	if !ok || len(anyOf) != 3 {
		t.Fatalf("show_overlay anyOf semantics changed: %+v", params["anyOf"])
	}
	for _, field := range []string{"clear", "message", "graphics"} {
		if props[field] == nil {
			t.Fatalf("show_overlay schema missing %s: %+v", field, props)
		}
	}
	if !strings.Contains(overlayTool.Function.Description, "overlay/revision_conflict") ||
		!strings.Contains(overlayTool.Function.Description, "idempotencyKey") {
		t.Fatalf("show_overlay description missing translation rules: %s", overlayTool.Function.Description)
	}
}

func TestParseToolCallShowOverlayIDRevisionIdempotency(t *testing.T) {
	valid := []struct {
		name    string
		args    string
		wantID  string
		wantRev int
		wantKey string
	}{
		{
			name:    "all identity fields",
			args:    `{"message":{"text":"hi"},"id":"msg-1","revision":2,"idempotencyKey":"retry:1._-A"}`,
			wantID:  "msg-1",
			wantRev: 2,
			wantKey: "retry:1._-A",
		},
		{
			name:   "omitted identity fields",
			args:   `{"message":{"text":"hi"}}`,
			wantID: "", wantRev: 0, wantKey: "",
		},
		{
			name:    "idempotency key only",
			args:    `{"message":{"text":"hi"},"idempotencyKey":"retry:1"}`,
			wantKey: "retry:1",
		},
	}
	for _, tc := range valid {
		turn, err := parseToolCall("show_overlay", json.RawMessage(tc.args))
		if err != nil {
			t.Fatalf("%s: parseToolCall: %v", tc.name, err)
		}
		if turn.Overlay == nil {
			t.Fatalf("%s: overlay missing", tc.name)
		}
		if turn.Overlay.ID != tc.wantID || turn.Overlay.IdempotencyKey != tc.wantKey {
			t.Fatalf("%s: id/key = %q/%q", tc.name, turn.Overlay.ID, turn.Overlay.IdempotencyKey)
		}
		if tc.wantRev == 0 {
			if turn.Overlay.Revision != nil {
				t.Fatalf("%s: expected omitted revision, got %d", tc.name, *turn.Overlay.Revision)
			}
		} else if turn.Overlay.Revision == nil || *turn.Overlay.Revision != tc.wantRev {
			t.Fatalf("%s: revision = %v, want %d", tc.name, turn.Overlay.Revision, tc.wantRev)
		}
	}

	valid64ID := strings.Repeat("a", agentbackend.OverlayMaxMessageIDChars)
	valid64Key := strings.Repeat("k", agentbackend.OverlayMaxIdempotencyKeyChars)
	if _, err := parseToolCall("show_overlay", json.RawMessage(`{"message":{"text":"hi"},"id":"`+valid64ID+`","revision":1000000,"idempotencyKey":"`+valid64Key+`"}`)); err != nil {
		t.Fatalf("boundary identity fields rejected: %v", err)
	}

	invalid := []struct {
		name string
		args string
	}{
		{"empty id", `{"message":{"text":"hi"},"id":""}`},
		{"null id", `{"message":{"text":"hi"},"id":null}`},
		{"wrong type id", `{"message":{"text":"hi"},"id":123}`},
		{"id space", `{"message":{"text":"hi"},"id":"bad id"}`},
		{"id colon", `{"message":{"text":"hi"},"id":"bad:id"}`},
		{"id slash", `{"message":{"text":"hi"},"id":"bad/id"}`},
		{"id reserved ovl- prefix", `{"message":{"text":"hi"},"id":"ovl-1"}`},
		{"id too long", `{"message":{"text":"hi"},"id":"` + strings.Repeat("a", agentbackend.OverlayMaxMessageIDChars+1) + `"}`},
		{"revision zero", `{"message":{"text":"hi"},"id":"msg-1","revision":0}`},
		{"revision negative", `{"message":{"text":"hi"},"id":"msg-1","revision":-1}`},
		{"revision too large", `{"message":{"text":"hi"},"id":"msg-1","revision":1000001}`},
		{"revision string", `{"message":{"text":"hi"},"id":"msg-1","revision":"2"}`},
		{"revision float", `{"message":{"text":"hi"},"id":"msg-1","revision":1.5}`},
		{"revision bool", `{"message":{"text":"hi"},"id":"msg-1","revision":true}`},
		{"revision null", `{"message":{"text":"hi"},"id":"msg-1","revision":null}`},
		{"revision without id", `{"message":{"text":"hi"},"revision":1}`},
		{"revision without id zero", `{"message":{"text":"hi"},"revision":0}`},
		{"empty idempotency key", `{"message":{"text":"hi"},"idempotencyKey":""}`},
		{"null idempotency key", `{"message":{"text":"hi"},"idempotencyKey":null}`},
		{"wrong type idempotency key", `{"message":{"text":"hi"},"idempotencyKey":5}`},
		{"idempotency key space", `{"message":{"text":"hi"},"idempotencyKey":"bad key"}`},
		{"idempotency key slash", `{"message":{"text":"hi"},"idempotencyKey":"bad/key"}`},
		{"idempotency key control", `{"message":{"text":"hi"},"idempotencyKey":"bad\nkey"}`},
		{"idempotency key too long", `{"message":{"text":"hi"},"idempotencyKey":"` + strings.Repeat("k", agentbackend.OverlayMaxIdempotencyKeyChars+1) + `"}`},
		{"clear with id", `{"clear":true,"id":"msg-1"}`},
		{"clear with empty id", `{"clear":true,"id":""}`},
		{"clear with revision", `{"clear":true,"revision":1}`},
		{"clear with idempotency key", `{"clear":true,"idempotencyKey":"retry:1"}`},
		{"clear with all identity fields", `{"clear":true,"id":"msg-1","revision":1,"idempotencyKey":"retry:1"}`},
	}
	for _, tc := range invalid {
		if _, err := parseToolCall("show_overlay", json.RawMessage(tc.args)); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
	}

	raw, err := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"role": "assistant",
				"tool_calls": []any{map[string]any{
					"id":   "call_bad_overlay",
					"type": "function",
					"function": map[string]any{
						"name":      "show_overlay",
						"arguments": `{"message":{"text":"hi"},"id":"ovl-reserved"}`,
					},
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	turn, _, err := parseChatResponse(raw, "sk-test-secret-123")
	if err != nil {
		t.Fatalf("parseChatResponse: %v", err)
	}
	if turn.ToolError == nil || turn.ToolError.Tool != "show_overlay" || turn.Overlay != nil {
		t.Fatalf("invalid overlay identity must become ToolError: %+v", turn)
	}
	if strings.Contains(turn.ToolError.Message, "sk-test-secret-123") {
		t.Fatalf("tool error leaked credential: %q", turn.ToolError.Message)
	}
}

func TestOverlayRevisionPromptAndContextRendering(t *testing.T) {
	for _, want := range []string{
		"overlay/revision_conflict",
		"currentRevision",
		"idempotencyKey",
		"idempotent duplicate",
		"duplicate=true",
		"must not be retried blindly",
		"never starting with ovl-",
		"NOT that the user read",
	} {
		if !strings.Contains(systemProtocolPrompt, want) {
			t.Fatalf("system prompt missing %q", want)
		}
	}

	dup := agentbackend.OverlayDeliveredResult("msg-1", 2, 3, true)
	conflict := agentbackend.OverlayConflictResult(agentbackend.OverlayErrorRevisionConflict, "overlay revision conflict", 5)
	messages, err := buildMessages(agentbackend.ProviderRequest{
		Input: "overlay results",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextOverlayResult, OverlayResult: &dup},
			{Kind: agentbackend.ContextOverlayResult, OverlayResult: &conflict},
		},
	})
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	userText, ok := messages[1].Content.(string)
	if !ok {
		t.Fatalf("user content type = %T", messages[1].Content)
	}
	for _, want := range []string{
		"overlayId=msg-1",
		"status=delivered",
		"delivery=delivered",
		"delivered=2",
		"revision=3",
		"duplicate=true",
		"status=rejected",
		"delivery=not_started",
		"errorCode=overlay/revision_conflict",
		"currentRevision=5",
		"does not confirm",
	} {
		if !strings.Contains(userText, want) {
			t.Fatalf("overlay_result context missing %q: %s", want, userText)
		}
	}
	if strings.Contains(userText, "acknowledged") && !strings.Contains(userText, "does not") {
		t.Fatalf("overlay_result context claims user acknowledgment: %s", userText)
	}
	if strings.Contains(userText, "no new overlay notification") && strings.Contains(userText, "user agreed") {
		t.Fatalf("duplicate note implies user agreement: %s", userText)
	}
}

func TestGenerateMapsShowOverlayToolCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"finish_reason": "tool_calls",
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []any{map[string]any{
						"id":   "call_overlay",
						"type": "function",
						"function": map[string]any{
							"name":      "show_overlay",
							"arguments": `{"message":{"text":"Step 1: click search"},"graphics":[{"kind":"arrow","anchor":{"kind":"windowPoint","x":100,"y":100,"x2":200,"y2":200}}]}`,
						},
					}},
				},
			}},
		})
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "overlay-test"})
	if err != nil {
		t.Fatal(err)
	}
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "show instructions",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-test-secret-123"),
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.Overlay == nil || turn.Overlay.Message == nil || turn.Overlay.Message.Text != "Step 1: click search" {
		t.Fatalf("overlay turn = %+v", turn)
	}
}
