package agentopenai

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReasoningEffortConfigValidationAndEncoding(t *testing.T) {
	for _, invalid := range []string{"minimal", "off", "medium", "none low"} {
		if _, err := New(Config{ReasoningEffort: invalid}); err == nil {
			t.Fatalf("ReasoningEffort %q must be rejected", invalid)
		}
	}
	for _, valid := range []string{"none", "low", "high", "max", " NONE "} {
		prov, err := New(Config{ReasoningEffort: valid})
		if err != nil {
			t.Fatalf("ReasoningEffort %q: %v", valid, err)
		}
		if prov.reasoning == "" {
			t.Fatalf("ReasoningEffort %q resolved to empty", valid)
		}
	}
	none, err := New(Config{ReasoningEffort: "none"})
	if err != nil {
		t.Fatalf("New none: %v", err)
	}
	raw, err := json.Marshal(chatRequest{Model: DefaultModel, Reasoning: none.reasoning})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"reasoning_effort":"none"`) {
		t.Fatalf("reasoning_effort missing from request: %s", raw)
	}
	def, err := New(Config{})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	raw, err = json.Marshal(chatRequest{Model: DefaultModel, Reasoning: def.reasoning})
	if err != nil {
		t.Fatalf("marshal default: %v", err)
	}
	if strings.Contains(string(raw), "reasoning_effort") {
		t.Fatalf("default request must omit reasoning_effort: %s", raw)
	}
}
