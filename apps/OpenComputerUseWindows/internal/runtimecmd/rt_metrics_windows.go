//go:build windows

package runtimecmd

import (
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const rtLatencyHistogramCap = 65536

var (
	rtQpcDLL       = windows.NewLazySystemDLL("kernel32.dll")
	rtProcQpc      = rtQpcDLL.NewProc("QueryPerformanceCounter")
	rtProcQpcFreq  = rtQpcDLL.NewProc("QueryPerformanceFrequency")
	rtQpcFreqOnce  sync.Once
	rtQpcFreqValue uint64
)

// qpcNowUs returns the Windows QPC clock in absolute microseconds, matching the
// helper's win::QpcNowUs() conversion so helper timestamps and runtime receive
// timestamps share one clock domain.
func qpcNowUs() uint64 {
	rtQpcFreqOnce.Do(func() {
		var freq int64
		r1, _, _ := rtProcQpcFreq.Call(uintptr(unsafe.Pointer(&freq)))
		if r1 != 0 && freq > 0 {
			rtQpcFreqValue = uint64(freq)
		}
	})
	freq := rtQpcFreqValue
	if freq == 0 {
		return 0
	}
	var counter int64
	r1, _, _ := rtProcQpc.Call(uintptr(unsafe.Pointer(&counter)))
	if r1 == 0 || counter <= 0 {
		return 0
	}
	ticks := uint64(counter)
	return (ticks/freq)*1000000 + ((ticks%freq)*1000000)/freq
}

// rtLatencyHistogram keeps bounded latency samples in microseconds. Once the
// cap is reached new observations replace pseudo-randomly selected slots so
// long sessions stay memory-bounded and report approximate=true.
type rtLatencyHistogram struct {
	mu           sync.Mutex
	samples      []uint64
	total        uint64
	approximate  bool
	overflowSeed uint64
}

func (h *rtLatencyHistogram) observe(us uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.total == 0 {
		h.samples = make([]uint64, 0, 1024)
		h.overflowSeed = 0x9e3779b97f4a7c15
	}
	h.total++
	if len(h.samples) < rtLatencyHistogramCap {
		h.samples = append(h.samples, us)
		return
	}
	h.approximate = true
	h.overflowSeed ^= h.overflowSeed << 13
	h.overflowSeed ^= h.overflowSeed >> 7
	h.overflowSeed ^= h.overflowSeed << 17
	idx := h.overflowSeed % rtLatencyHistogramCap
	h.samples[idx] = us
}

type rtLatencyStats struct {
	Count       int     `json:"count"`
	MinMs       float64 `json:"minMs"`
	AvgMs       float64 `json:"avgMs"`
	P50Ms       float64 `json:"p50Ms"`
	P90Ms       float64 `json:"p90Ms"`
	P95Ms       float64 `json:"p95Ms"`
	P99Ms       float64 `json:"p99Ms"`
	MaxMs       float64 `json:"maxMs"`
	Approximate bool    `json:"approximate,omitempty"`
}

func roundMs(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func percentileSorted(samples []uint64, p float64) uint64 {
	n := len(samples)
	if n == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return samples[idx]
}

func (h *rtLatencyHistogram) stats() rtLatencyStats {
	h.mu.Lock()
	total := h.total
	approx := h.approximate
	src := append([]uint64(nil), h.samples...)
	h.mu.Unlock()
	if len(src) == 0 || total == 0 {
		return rtLatencyStats{}
	}
	sort.Slice(src, func(i, j int) bool { return src[i] < src[j] })
	var sum uint64
	for _, v := range src {
		sum += v
	}
	avg := float64(sum) / float64(len(src))
	return rtLatencyStats{
		Count:       int(total),
		MinMs:       roundMs(float64(src[0]) / 1000),
		AvgMs:       roundMs(avg / 1000),
		P50Ms:       roundMs(float64(percentileSorted(src, 0.50)) / 1000),
		P90Ms:       roundMs(float64(percentileSorted(src, 0.90)) / 1000),
		P95Ms:       roundMs(float64(percentileSorted(src, 0.95)) / 1000),
		P99Ms:       roundMs(float64(percentileSorted(src, 0.99)) / 1000),
		MaxMs:       roundMs(float64(src[len(src)-1]) / 1000),
		Approximate: approx,
	}
}

// rtRuntimeMetrics aggregates local latency diagnostics for runtime.state.
// Values are timing-only and never exposed on the frozen ocu.control protocol.
type rtRuntimeMetrics struct {
	baseQpcUs        atomic.Uint64
	framesReceived   atomic.Uint64
	framesSuppressed atomic.Uint64

	captureToEncode    rtLatencyHistogram
	encodeToGoReceive  rtLatencyHistogram
	captureToGoReceive rtLatencyHistogram
	parseToDispatch    rtLatencyHistogram
}

func (m *rtRuntimeMetrics) setBaseQpcUs(base uint64) {
	m.baseQpcUs.Store(base)
}

func (m *rtRuntimeMetrics) observeMediaSample(captureStartUs, encodeDoneUs, recvUs uint64) {
	m.framesReceived.Add(1)
	base := m.baseQpcUs.Load()
	if base == 0 || recvUs == 0 {
		return
	}
	if encodeDoneUs >= captureStartUs {
		m.captureToEncode.observe(encodeDoneUs - captureStartUs)
	}
	captureAbs := base + captureStartUs
	if recvUs >= captureAbs {
		m.captureToGoReceive.observe(recvUs - captureAbs)
	}
	encodeAbs := base + encodeDoneUs
	if recvUs >= encodeAbs {
		m.encodeToGoReceive.observe(recvUs - encodeAbs)
	}
}

// observeActionDispatch records action parse-to-dispatch overhead. The
// measurement starts when the complete action line arrives and ends right
// before the execution backend is called, minus explicit excluded intervals
// (security confirmation, its capture pause/resume and preflight UIA
// observation) per the delivery roadmap's dual-track definition.
func (m *rtRuntimeMetrics) observeActionDispatch(arrivedUs, dispatchUs, excludedUs uint64) {
	if arrivedUs == 0 || dispatchUs < arrivedUs {
		return
	}
	elapsed := dispatchUs - arrivedUs
	if excludedUs >= elapsed {
		elapsed = 0
	} else {
		elapsed -= excludedUs
	}
	m.parseToDispatch.observe(elapsed)
}

func (m *rtRuntimeMetrics) snapshot() map[string]any {
	return map[string]any{
		"clock": "qpc",
		"media": map[string]any{
			"framesReceived":     m.framesReceived.Load(),
			"framesSuppressed":   m.framesSuppressed.Load(),
			"captureToEncode":    m.captureToEncode.stats(),
			"encodeToGoReceive":  m.encodeToGoReceive.stats(),
			"captureToGoReceive": m.captureToGoReceive.stats(),
		},
		"actions": map[string]any{
			"parseToDispatch": m.parseToDispatch.stats(),
		},
	}
}

func rtHelperBaseQpcUs(result map[string]any) uint64 {
	v := helperInt(result["baseQpcUs"])
	if v <= 0 {
		return 0
	}
	return uint64(v)
}
