//go:build windows

package runtimecmd

import (
	"math"
	"testing"
)

func TestRuntimeMetricsHistogramAndSampleLatency(t *testing.T) {
	q1 := qpcNowUs()
	if q1 == 0 {
		t.Fatal("qpcNowUs returned 0")
	}
	q2 := qpcNowUs()
	if q2 < q1 {
		t.Fatalf("qpcNowUs moved backwards: %d -> %d", q1, q2)
	}

	var m rtRuntimeMetrics
	base := uint64(1_000_000)
	m.setBaseQpcUs(base)
	// capture 1ms, encode done 4ms after base, Go receive 5ms after base.
	m.observeMediaSample(1_000, 4_000, base+5_000)
	m.observeActionDispatch(10_000, 12_500, 0)
	m.observeActionDispatch(20_000, 28_500, 8_100)

	snap := m.snapshot()
	if snap["clock"] != "qpc" {
		t.Fatalf("clock = %#v", snap["clock"])
	}
	media := snap["media"].(map[string]any)
	if got := media["framesReceived"].(uint64); got != 1 {
		t.Fatalf("framesReceived = %d", got)
	}
	c2e := media["captureToEncode"].(rtLatencyStats)
	if c2e.Count != 1 || math.Abs(c2e.P50Ms-3.0) > 0.001 {
		t.Fatalf("captureToEncode = %#v", c2e)
	}
	e2g := media["encodeToGoReceive"].(rtLatencyStats)
	if e2g.Count != 1 || math.Abs(e2g.P50Ms-1.0) > 0.001 {
		t.Fatalf("encodeToGoReceive = %#v", e2g)
	}
	c2g := media["captureToGoReceive"].(rtLatencyStats)
	if c2g.Count != 1 || math.Abs(c2g.P50Ms-4.0) > 0.001 {
		t.Fatalf("captureToGoReceive = %#v", c2g)
	}
	actions := snap["actions"].(map[string]any)
	p2d := actions["parseToDispatch"].(rtLatencyStats)
	if p2d.Count != 2 || math.Abs(p2d.P95Ms-2.5) > 0.001 {
		t.Fatalf("parseToDispatch = %#v", p2d)
	}
	// Excluded time larger than elapsed clamps to zero.
	m.observeActionDispatch(30_000, 31_000, 5_000)
	if got := m.snapshot()["actions"].(map[string]any)["parseToDispatch"].(rtLatencyStats); got.Count != 3 || got.MinMs != 0 {
		t.Fatalf("excluded clamp = %#v", got)
	}
}

func TestRuntimeMetricsHistogramBoundedAndPercentiles(t *testing.T) {
	var h rtLatencyHistogram
	for i := 0; i < rtLatencyHistogramCap+250; i++ {
		h.observe(uint64((i%100)+1) * 1000)
	}
	st := h.stats()
	if st.Count != rtLatencyHistogramCap+250 {
		t.Fatalf("count = %d", st.Count)
	}
	if !st.Approximate {
		t.Fatal("expected approximate after exceeding histogram cap")
	}
	if st.P50Ms < 40 || st.P50Ms > 60 || st.P95Ms < 85 || st.P95Ms > 100 {
		t.Fatalf("unexpected percentiles: %#v", st)
	}
	if st.MinMs != 1 || st.MaxMs != 100 {
		t.Fatalf("unexpected min/max: %#v", st)
	}
}
