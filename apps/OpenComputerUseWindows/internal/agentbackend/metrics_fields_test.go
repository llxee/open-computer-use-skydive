package agentbackend

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTurnMetricsNewFieldsJSONAndClone(t *testing.T) {
	m := &TurnMetrics{
		TurnDurationMs:            1,
		ObserveRetries:            2,
		ImageRetries:              3,
		StaleObservationsDropped:  4,
		StaleFramesDropped:        5,
		ObservationFreshMs:        6.5,
		FramePushNewestOverBudget: 7,
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		`"observeRetries":2`,
		`"imageRetries":3`,
		`"staleObservationsDropped":4`,
		`"staleFramesDropped":5`,
		`"observationFreshMs":6.5`,
		`"framePushNewestOverBudget":7`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("marshaled metrics missing %s: %s", want, text)
		}
	}

	joined := &TurnMetrics{}
	raw, err = json.Marshal(joined)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	emptyText := string(raw)
	for _, omitted := range []string{
		"observeRetries", "imageRetries", "staleObservationsDropped",
		"staleFramesDropped", "observationFreshMs", "framePushNewestOverBudget",
	} {
		if strings.Contains(emptyText, omitted) {
			t.Fatalf("empty metrics should omit %s: %s", omitted, emptyText)
		}
	}

	clone := cloneTurnMetrics(m)
	if clone == nil || clone == m {
		t.Fatal("cloneTurnMetrics did not copy")
	}
	if clone.ObserveRetries != 2 || clone.ImageRetries != 3 ||
		clone.StaleObservationsDropped != 4 || clone.StaleFramesDropped != 5 ||
		clone.ObservationFreshMs != 6.5 || clone.FramePushNewestOverBudget != 7 {
		t.Fatalf("clone fields = %+v", clone)
	}
}
