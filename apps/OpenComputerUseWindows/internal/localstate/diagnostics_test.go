package localstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestDiagnosticsRingBoundsAndSnapshotCopy(t *testing.T) {
	ring := NewDiagnosticsRing(3)
	if ring.Capacity() != 3 {
		t.Fatalf("capacity = %d, want 3", ring.Capacity())
	}
	if NewDiagnosticsRing(0).Capacity() != DefaultDiagnosticsCapacity {
		t.Fatalf("default capacity mismatch")
	}
	for i := 1; i <= 5; i++ {
		ev := ring.Add(DiagnosticsEvent{
			TimestampUs: int64(i) * 100,
			Level:       "INFO",
			Component:   "rtcore",
			Event:       fmt.Sprintf("evt-%d", i),
			Attributes:  map[string]string{"fps": fmt.Sprintf("%d", i)},
		})
		if ev.Seq != uint64(i) {
			t.Fatalf("seq = %d, want %d", ev.Seq, i)
		}
	}
	if ring.Len() != 3 {
		t.Fatalf("len = %d, want 3", ring.Len())
	}
	snap := ring.Snapshot()
	if snap.Version != DiagnosticsSchemaVersion || snap.Capacity != 3 || len(snap.RecentEvents) != 3 {
		t.Fatalf("unexpected snapshot header: %+v", snap)
	}
	for i, ev := range snap.RecentEvents {
		wantSeq := uint64(i + 3)
		if ev.Seq != wantSeq || ev.Event != fmt.Sprintf("evt-%d", i+3) || ev.TimestampUs != int64(i+3)*100 {
			t.Fatalf("snapshot event[%d] = %+v", i, ev)
		}
		if ev.Level != "info" {
			t.Fatalf("level should be normalized to lowercase, got %q", ev.Level)
		}
	}
	if snap.GeneratedAtUs == 0 {
		t.Fatalf("snapshot generatedAtUs should be set")
	}

	// Mutating the snapshot must not mutate the ring.
	snap.RecentEvents[0].Attributes["fps"] = "tampered"
	snap2 := ring.Snapshot()
	if snap2.RecentEvents[0].Attributes["fps"] != "3" {
		t.Fatalf("ring state mutated through snapshot copy: %+v", snap2.RecentEvents[0])
	}

	// Missing timestamp is filled in.
	ev := ring.Add(DiagnosticsEvent{Event: "auto-ts"})
	if ev.TimestampUs == 0 {
		t.Fatalf("timestamp should be auto-filled")
	}
	if ring.Len() != 3 {
		t.Fatalf("ring grew past capacity: %d", ring.Len())
	}
}

func TestDiagnosticsRedactionAndAttributeBounds(t *testing.T) {
	const sentinel = "SENTINEL_DIAG_SECRET_42"
	ring := NewDiagnosticsRing(10)
	attrs := map[string]string{
		"token":         sentinel,
		"password":      sentinel,
		"prompt":        sentinel,
		"body":          sentinel,
		"content":       sentinel,
		"params":        sentinel,
		"type_text":     sentinel,
		"set_value":     sentinel,
		"nonce":         sentinel,
		"authorization": sentinel,
		"fps":           "60",
		"safe":          "ok",
	}
	sanitized := ring.Add(DiagnosticsEvent{
		TimestampUs: 123,
		Level:       "error",
		Component:   "safety",
		SessionID:   "sess-1",
		Event:       "consent_denied",
		OCUCode:     "safety/denied",
		Reason:      "denied password=" + sentinel + " type_text=" + sentinel + " Bearer " + sentinel,
		Attributes:  attrs,
	})
	// Mutating the caller's map after Add must not affect the ring.
	attrs["fps"] = "999"

	if bytes.Contains([]byte(sanitized.Reason), []byte(sentinel)) {
		t.Fatalf("reason leaked sentinel: %s", sanitized.Reason)
	}
	if !strings.Contains(sanitized.Reason, "[redacted]") {
		t.Fatalf("reason should contain redaction marker: %s", sanitized.Reason)
	}
	if sanitized.SessionID != "sess-1" {
		t.Fatalf("session id altered: %s", sanitized.SessionID)
	}
	for _, key := range []string{"token", "password", "prompt", "body", "content", "params", "type_text", "set_value", "nonce", "authorization"} {
		if sanitized.Attributes[key] != redactedValue {
			t.Fatalf("attribute %q = %q, want %q", key, sanitized.Attributes[key], redactedValue)
		}
	}
	if sanitized.Attributes["fps"] != "60" || sanitized.Attributes["safe"] != "ok" {
		t.Fatalf("safe attributes altered: %+v", sanitized.Attributes)
	}

	snap := ring.Snapshot()
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if bytes.Contains(data, []byte(sentinel)) {
		t.Fatalf("diagnostics snapshot leaked sentinel: %s", data)
	}
	if !bytes.Contains(data, []byte(`"fps":"60"`)) {
		t.Fatalf("diagnostics snapshot missing safe attribute: %s", data)
	}

	// Attribute count is bounded deterministically.
	many := map[string]string{}
	for i := 0; i < 50; i++ {
		many[fmt.Sprintf("k%02d", i)] = fmt.Sprintf("v%02d", i)
	}
	ev := ring.Add(DiagnosticsEvent{Event: "many", Attributes: many})
	if len(ev.Attributes) > maxDiagnosticAttrs {
		t.Fatalf("attributes = %d, want <= %d", len(ev.Attributes), maxDiagnosticAttrs)
	}
	if _, ok := ev.Attributes["k00"]; !ok {
		t.Fatalf("expected first sorted attribute k00 to be retained")
	}
	if _, ok := ev.Attributes["k49"]; ok {
		t.Fatalf("expected overflow attribute k49 to be dropped")
	}

	// Long reason/value/event strings are bounded.
	long := strings.Repeat("x", 2000)
	ev = ring.Add(DiagnosticsEvent{
		Event:      long,
		Reason:     long,
		Attributes: map[string]string{"note": long},
	})
	if len(ev.Event) > 64 || len(ev.Reason) > maxDiagnosticReasonBytes || len(ev.Attributes["note"]) > maxDiagnosticValueBytes {
		t.Fatalf("diagnostic fields not bounded: event=%d reason=%d attr=%d", len(ev.Event), len(ev.Reason), len(ev.Attributes["note"]))
	}
}
