package agentbackend

import "testing"

func TestSelectFramePushFramesKeepsNewestUnderMaxFrames(t *testing.T) {
	frames := []ImageRef{
		{FrameID: 1, Format: "jpeg", Data: []byte("one")},
		{FrameID: 2, Format: "jpeg", Data: []byte("two")},
		{FrameID: 3, Format: "jpeg", Data: []byte("three")},
	}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(nil, frames, 2, DefaultFramePushMaxBytes)
	if len(delivered) != 2 || delivered[0].FrameID != 2 || delivered[1].FrameID != 3 {
		t.Fatalf("maxFrames delivered = %+v, want newest frames 2,3", delivered)
	}
	if skipped != 0 || omitted != 1 || !truncated || budgetOmitted || newestOverBudget {
		t.Fatalf("maxFrames metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
}

func TestSelectFramePushFramesByteBudgetNeverLetsOlderDisplaceNewest(t *testing.T) {
	frames := []ImageRef{
		{FrameID: 1, Format: "jpeg", Data: make([]byte, 40)},
		{FrameID: 2, Format: "jpeg", Data: make([]byte, 50)},
	}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(nil, frames, 0, 55)
	if len(delivered) != 1 || delivered[0].FrameID != 2 {
		t.Fatalf("byte budget delivered = %+v, want only newest frame 2", delivered)
	}
	if skipped != 0 || omitted != 1 || !truncated || !budgetOmitted || newestOverBudget {
		t.Fatalf("byte budget metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}

	// Newest alone exceeds maxBytes: older small frames must never be returned.
	frames = []ImageRef{
		{FrameID: 1, Format: "jpeg", Data: make([]byte, 10)},
		{FrameID: 2, Format: "jpeg", Data: make([]byte, 100)},
	}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget = selectFramePushFrames(nil, frames, 0, 50)
	if len(delivered) != 0 {
		t.Fatalf("newest-over-budget delivered = %+v, want none", delivered)
	}
	if skipped != 0 || omitted != 2 || !truncated || !budgetOmitted || !newestOverBudget {
		t.Fatalf("newest-over-budget metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
}

func TestSelectFramePushFramesCombinedBudgetsKeepNewest(t *testing.T) {
	frames := []ImageRef{
		{FrameID: 1, Format: "jpeg", Data: make([]byte, 10)},
		{FrameID: 2, Format: "jpeg", Data: make([]byte, 100)},
		{FrameID: 3, Format: "jpeg", Data: make([]byte, 40)},
	}
	delivered, skipped, omitted, truncated, budgetOmitted, newestOverBudget := selectFramePushFrames(nil, frames, 2, 50)
	if len(delivered) != 1 || delivered[0].FrameID != 3 {
		t.Fatalf("combined budget delivered = %+v, want only newest frame 3", delivered)
	}
	if skipped != 0 || omitted != 2 || !truncated || !budgetOmitted || newestOverBudget {
		t.Fatalf("combined budget metadata skipped=%d omitted=%d truncated=%t budgetOmitted=%t newestOverBudget=%t", skipped, omitted, truncated, budgetOmitted, newestOverBudget)
	}
}
