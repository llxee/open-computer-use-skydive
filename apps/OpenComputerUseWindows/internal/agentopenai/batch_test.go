package agentopenai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

func findChatTool(t *testing.T, name string) chatTool {
	t.Helper()
	for _, tool := range chatTools() {
		if tool.Function.Name == name {
			return tool
		}
	}
	t.Fatalf("tool %s missing", name)
	return chatTool{}
}

func TestPerformActionsSchema(t *testing.T) {
	perform := findChatTool(t, "perform_action")
	batch := findChatTool(t, "perform_actions")

	if batch.Function.Parameters["type"] != "object" || batch.Function.Parameters["additionalProperties"] != false {
		t.Fatalf("perform_actions parameters = %#v", batch.Function.Parameters)
	}
	required := batch.Function.Parameters["required"].([]string)
	if len(required) != 1 || required[0] != "actions" {
		t.Fatalf("perform_actions required = %#v", required)
	}
	props := batch.Function.Parameters["properties"].(map[string]any)
	rawActions, ok := props["actions"].(map[string]any)
	if !ok {
		t.Fatalf("perform_actions actions schema = %#v", props["actions"])
	}
	if rawActions["type"] != "array" || rawActions["minItems"] != 1 || rawActions["maxItems"] != agentbackend.MaxBatchSteps {
		t.Fatalf("actions array schema = %#v", rawActions)
	}
	if rawActions["maxItems"] != 8 {
		t.Fatalf("actions maxItems = %v, want 8", rawActions["maxItems"])
	}
	items := rawActions["items"].(map[string]any)
	if items["type"] != "object" || items["additionalProperties"] != false {
		t.Fatalf("actions item schema = %#v", items)
	}
	if got := items["required"].([]string); len(got) != 1 || got[0] != "type" {
		t.Fatalf("actions item required = %#v", got)
	}
	itemProps := items["properties"].(map[string]any)

	// perform_action stays unchanged and both tools share target/params schema.
	performProps := perform.Function.Parameters["properties"].(map[string]any)
	if _, exists := performProps["actions"]; exists {
		t.Fatal("perform_action gained an actions property")
	}
	if got := perform.Function.Parameters["required"].([]string); len(got) != 1 || got[0] != "type" {
		t.Fatalf("perform_action required = %#v", got)
	}
	if !reflect.DeepEqual(itemProps["target"], performProps["target"]) {
		t.Fatal("perform_actions target schema differs from perform_action")
	}
	if !reflect.DeepEqual(itemProps["params"], performProps["params"]) {
		t.Fatal("perform_actions params schema differs from perform_action")
	}
	batchTypes := itemProps["type"].(map[string]any)["enum"].([]string)
	performTypes := performProps["type"].(map[string]any)["enum"].([]string)
	if !reflect.DeepEqual(batchTypes, performTypes) {
		t.Fatalf("type enum mismatch: batch=%#v perform=%#v", batchTypes, performTypes)
	}
	for _, typ := range batchTypes {
		switch typ {
		case "click", "hover", "drag", "move", "type_text", "press_key", "set_value", "scroll", "wait":
		default:
			t.Fatalf("perform_actions type enum exposed unsupported action %q", typ)
		}
	}
}

func TestParsePerformActions(t *testing.T) {
	turn, err := parseToolCall("perform_actions", []byte(`{"actions":[
		{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"method":"auto","button":"left","clickCount":1}},
		{"type":"type_text","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"method":"auto","text":"hello"}},
		{"type":"press_key","target":{"kind":"element","snapshotId":"snap_1","elementIndex":2},"params":{"method":"auto","key":"enter"}}
	]}`))
	if err != nil {
		t.Fatalf("parse perform_actions: %v", err)
	}
	if turn.Action != nil || turn.RequestImages != nil || turn.FinalAnswer != "" || turn.ToolError != nil {
		t.Fatalf("unexpected turn fields: %+v", turn)
	}
	if len(turn.Actions) != 3 {
		t.Fatalf("actions = %+v", turn.Actions)
	}
	wantTypes := []agentbackend.ActionType{agentbackend.ActionClick, agentbackend.ActionTypeText, agentbackend.ActionPressKey}
	for i, action := range turn.Actions {
		if action.Type != wantTypes[i] {
			t.Errorf("action %d type = %q, want %q", i, action.Type, wantTypes[i])
		}
		if action.Target["snapshotId"] != "snap_1" {
			t.Errorf("action %d target = %#v", i, action.Target)
		}
	}
	if turn.Actions[1].Params["text"] != "hello" || turn.Actions[2].Params["key"] != "enter" {
		t.Fatalf("action params = %#v / %#v", turn.Actions[1].Params, turn.Actions[2].Params)
	}

	turn, err = parseToolCall("perform_actions", []byte(`{"actions":[{"type":"wait","params":{"durationMs":100}}]}`))
	if err != nil || len(turn.Actions) != 1 || turn.Actions[0].Type != agentbackend.ActionWait {
		t.Fatalf("wait-only batch = %+v err=%v", turn, err)
	}
}

func TestParsePerformActionsRejectsMalformed(t *testing.T) {
	waits := func(n int, durationMs int) string {
		steps := make([]string, n)
		for i := range steps {
			steps[i] = fmt.Sprintf(`{"type":"wait","params":{"durationMs":%d}}`, durationMs)
		}
		return `{"actions":[` + strings.Join(steps, ",") + `]}`
	}
	longText := strings.Repeat("s", 9000)
	cases := []struct {
		name string
		args string
	}{
		{"not an object", `[]`},
		{"missing actions", `{}`},
		{"empty actions", `{"actions":[]}`},
		{"null actions", `{"actions":null}`},
		{"too many actions", waits(agentbackend.MaxBatchSteps+1, 1)},
		{"missing type", `{"actions":[{"params":{"text":"x"}}]}`},
		{"empty type", `{"actions":[{"type":"","target":{"kind":"element","snapshotId":"snap_1","elementIndex":1}}]}`},
		{"unknown step field", `{"actions":[{"type":"wait","bogus":1}]}`},
		{"unknown top field", `{"actions":[{"type":"wait"}],"bogus":1}`},
		{"trailing token", `{"actions":[{"type":"wait"}]} {}`},
		{"empty snapshot", `{"actions":[{"type":"click","target":{"kind":"element","snapshotId":"","elementIndex":1}}]}`},
		{"null snapshot", `{"actions":[{"type":"click","target":{"kind":"element","snapshotId":null,"elementIndex":1}}]}`},
		{"non-string snapshot", `{"actions":[{"type":"click","target":{"kind":"element","snapshotId":42,"elementIndex":1}}]}`},
		{"mixed snapshots", `{"actions":[
			{"type":"click","target":{"kind":"element","snapshotId":"snap_1","elementIndex":1}},
			{"type":"click","target":{"kind":"element","snapshotId":"snap_2","elementIndex":1}}
		]}`},
		{"text budget", fmt.Sprintf(`{"actions":[
			{"type":"type_text","target":{"kind":"element","snapshotId":"snap_1","elementIndex":1},"params":{"text":%q}},
			{"type":"type_text","target":{"kind":"element","snapshotId":"snap_1","elementIndex":1},"params":{"text":%q}}
		]}`, longText, longText)},
		{"wait budget", waits(2, 30001)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseToolCall("perform_actions", []byte(tc.args))
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !strings.HasPrefix(err.Error(), "agentopenai: ") {
				t.Fatalf("error not prefixed: %v", err)
			}
			if strings.Contains(err.Error(), strings.Repeat("s", 20)) {
				t.Fatalf("error echoed typed text: %v", err)
			}
		})
	}
}

func TestPerformActionsParseErrorBecomesToolError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"perform_actions","arguments":"{\"actions\":[]}"}}]}}]}`))
	}))
	defer server.Close()
	prov, err := New(Config{Endpoint: server.URL, SessionID: "s"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	turn, err := prov.Generate(context.Background(), agentbackend.ProviderRequest{
		Input:      "x",
		Model:      DefaultModel,
		Credential: agentbackend.Secret("sk-x"),
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if turn.ToolError == nil || turn.ToolError.Tool != "perform_actions" {
		t.Fatalf("tool error = %+v", turn.ToolError)
	}
	if !strings.Contains(turn.ToolError.Message, "at least one action") {
		t.Fatalf("tool error message = %q", turn.ToolError.Message)
	}
}

func TestBuildMessagesRendersBatchResult(t *testing.T) {
	longErr := strings.Repeat("x", 600)
	req := agentbackend.ProviderRequest{
		Input: "task",
		Context: []agentbackend.ContextItem{
			{Kind: agentbackend.ContextBatchResult, BatchResult: &agentbackend.BatchResult{
				Status:       "partial",
				Total:        3,
				Delivered:    1,
				StoppedAt:    2,
				ErrorCode:    "runtime/target_stale",
				ErrorMessage: longErr,
				Steps: []agentbackend.BatchStepResult{
					{Index: 1, ActionID: "turn-1-step-1-1", Type: agentbackend.ActionClick, Status: "delivered", Delivery: agentbackend.DeliveryDelivered},
					{Index: 2, ActionID: "turn-1-step-1-2", Type: agentbackend.ActionTypeText, Status: "failed", Delivery: agentbackend.DeliveryNotStarted, ErrorCode: "runtime/target_stale", ErrorMessage: "target is stale"},
					{Index: 3, ActionID: "turn-1-step-1-3", Type: agentbackend.ActionPressKey, Status: "not_started", Delivery: agentbackend.DeliveryNotStarted},
				},
			}},
		},
	}
	msgs, err := buildMessages(req)
	if err != nil {
		t.Fatalf("buildMessages: %v", err)
	}
	content, _ := msgs[1].Content.(string)
	for _, want := range []string{
		"batch_result status=partial total=3 delivered=1 stoppedAt=2 errorCode=runtime/target_stale",
		"step=1 actionId=turn-1-step-1-1 type=click status=delivered delivery=delivered",
		"step=2 actionId=turn-1-step-1-2 type=type_text status=failed delivery=not_started errorCode=runtime/target_stale errorMessage=target is stale",
		"step=3 actionId=turn-1-step-1-3 type=press_key status=not_started delivery=not_started",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("batch_result prompt missing %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, longErr) {
		t.Fatal("batch_result error message was not bounded")
	}
}
