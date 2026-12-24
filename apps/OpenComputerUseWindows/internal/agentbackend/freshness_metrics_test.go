package agentbackend

import (
	"testing"
	"time"
)

func TestObservationWatermarkReportsFreshnessMetrics(t *testing.T) {
	now := time.Unix(1700001000, 0).UTC()
	w := newObservationWatermarkWithNow(func() time.Time { return now })

	initial := freshnessTestObs("snap_1", 1, 1)
	initialFrame := ImageRef{FrameID: 1, Format: "jpeg", Data: []byte("frame-1")}
	initial.Image = &initialFrame
	w.stampObservation(&initial)

	w.recordWriteAction("action-1")
	now = now.Add(25 * time.Millisecond)

	fresh := freshnessTestObs("snap_2", 2, 2)
	w.stampObservation(&fresh)
	if fresh.Stale || !fresh.ObservedAfterAction || fresh.AfterActionID != "action-1" {
		t.Fatalf("fresh post-action observation = %+v", fresh)
	}

	// Later accepted observations for the same action must not extend the
	// first-fresh latency measurement.
	now = now.Add(500 * time.Millisecond)
	later := freshnessTestObs("snap_3", 3, 3)
	w.stampObservation(&later)
	if later.Stale || !later.ObservedAfterAction {
		t.Fatalf("later post-action observation = %+v", later)
	}

	staleObs := freshnessTestObs("snap_1", 1, 1)
	w.stampObservation(&staleObs)
	if !staleObs.Stale {
		t.Fatalf("stale observation = %+v, want stale", staleObs)
	}

	oldFrame := ImageRef{FrameID: 1, Format: "jpeg", Data: []byte("old-frame")}
	w.stampImage(&oldFrame)
	if !oldFrame.Stale {
		t.Fatalf("old frame = %+v, want stale", oldFrame)
	}
	staleItem := &ContextItem{
		Kind: ContextImages,
		Images: []ImageRef{
			{FrameID: 1, Format: "jpeg", Data: []byte("a")},
			{FrameID: 2, Format: "jpeg", Data: []byte("b")},
		},
	}
	w.stampContextImages(staleItem, true)
	if !staleItem.Images[0].Stale || !staleItem.Images[1].Stale {
		t.Fatalf("stale context images = %+v, want stale", staleItem.Images)
	}

	m := &TurnMetrics{}
	w.reportMetrics(m)
	if m.StaleObservationsDropped != 1 || m.StaleFramesDropped != 3 || m.ObservationFreshMs != 25 {
		t.Fatalf("freshness metrics = %+v, want dropped obs=1 frames=3 freshMs=25", m)
	}

	// No fresh post-action observation yields zero ObservationFreshMs.
	empty := newObservationWatermarkWithNow(func() time.Time { return now })
	seen := freshnessTestObs("snap_2", 2, 2)
	empty.stampObservation(&seen)
	empty.recordWriteAction("action-2")
	stale := freshnessTestObs("snap_1", 1, 1)
	empty.stampObservation(&stale)
	emptyMetrics := &TurnMetrics{}
	empty.reportMetrics(emptyMetrics)
	if emptyMetrics.ObservationFreshMs != 0 || emptyMetrics.StaleObservationsDropped != 1 {
		t.Fatalf("no fresh observation metrics = %+v, want freshMs=0 staleObs=1", emptyMetrics)
	}
}
