package input

import (
	"sync"
	"testing"
)

const testBaseUs int64 = 1_000_000

func TestClassifierIgnoresLocalTrustedInjection(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})

	localMove := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 100, DY: 100, TimestampUs: testBaseUs, LocalMagic: true}, testBaseUs)
	if !localMove.Ignored || localMove.Takeover || localMove.Stop || localMove.Reason != "local_injected" {
		t.Fatalf("local magic move = %#v", localMove)
	}

	localKey := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: testBaseUs + 1, Injected: true, LocalMagic: true}, testBaseUs+1)
	if !localKey.Ignored || localKey.Takeover || localKey.Reason != "local_injected" {
		t.Fatalf("local magic key = %#v", localKey)
	}

	injectorSource := c.Classify(InputActivity{Kind: ActivityMouseButtonDown, Code: 0, TimestampUs: testBaseUs + 2, Source: ActivitySourceLocalInjector}, testBaseUs+2)
	if !injectorSource.Ignored || injectorSource.Takeover {
		t.Fatalf("local injector source = %#v", injectorSource)
	}

	unknownLocalKind := c.Classify(InputActivity{Kind: "weird", TimestampUs: testBaseUs + 3, LocalMagic: true}, testBaseUs+3)
	if !unknownLocalKind.Ignored || unknownLocalKind.Takeover {
		t.Fatalf("local injected unknown kind = %#v", unknownLocalKind)
	}

	// Local injected movement never contributes to the real movement
	// accumulator.
	fresh := NewClassifier(ClassifierConfig{})
	if got := fresh.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("real dx=3 triggered too early: %#v", got)
	}
	if got := fresh.Classify(InputActivity{Kind: ActivityMouseMove, DX: 100, TimestampUs: testBaseUs + 1_000, LocalMagic: true}, testBaseUs+1_000); !got.Ignored {
		t.Fatalf("injected move not ignored: %#v", got)
	}
	if got := fresh.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs + 10_000}, testBaseUs+10_000); !got.Takeover || got.Trigger != TriggerMovement {
		t.Fatalf("real dx=1 after ignored injection = %#v, want movement takeover", got)
	}

	// Local injected Esc neither counts toward nor breaks double-Esc.
	esc := NewClassifier(ClassifierConfig{})
	if got := esc.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs); !got.Takeover || got.Stop {
		t.Fatalf("first real Esc = %#v", got)
	}
	if got := esc.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 300_000, LocalMagic: true, Source: ActivitySourceLocalInjector}, testBaseUs+300_000); !got.Ignored {
		t.Fatalf("injected Esc = %#v", got)
	}
	if got := esc.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 500_000}, testBaseUs+500_000); !got.Stop || got.Takeover {
		t.Fatalf("second real Esc after injected Esc = %#v, want stop", got)
	}
}

func TestClassifierExternalInjectionAndUnknownAreConservative(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})

	extKey := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: testBaseUs, Injected: true}, testBaseUs)
	if !extKey.Takeover || !extKey.ExternalInjected || extKey.Trigger != TriggerKeyDown {
		t.Fatalf("external injected key = %#v", extKey)
	}

	extSource := c.Classify(InputActivity{Kind: ActivityMouseButtonDown, Code: 0, TimestampUs: testBaseUs + 1, Source: ActivitySourceExternalInjected}, testBaseUs+1)
	if !extSource.Takeover || !extSource.ExternalInjected || extSource.Trigger != TriggerMouseButton {
		t.Fatalf("external injected source = %#v", extSource)
	}

	extMove := NewClassifier(ClassifierConfig{}).Classify(InputActivity{Kind: ActivityMouseMove, DX: 4, TimestampUs: testBaseUs, Injected: true}, testBaseUs)
	if !extMove.Takeover || !extMove.ExternalInjected || extMove.Trigger != TriggerMovement {
		t.Fatalf("external injected move = %#v", extMove)
	}

	// Missing source/unknown fields still trigger fail-safe as physical input.
	unknown := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: 0, TimestampUs: testBaseUs + 2}, testBaseUs+2)
	if !unknown.Takeover || unknown.ExternalInjected || unknown.Trigger != TriggerKeyDown {
		t.Fatalf("unknown source key = %#v", unknown)
	}
	unknownKind := c.Classify(InputActivity{Kind: "mystery", TimestampUs: testBaseUs + 3}, testBaseUs+3)
	if !unknownKind.Takeover || unknownKind.Trigger != TriggerFailsafe || unknownKind.Reason != "unknown_activity_failsafe" {
		t.Fatalf("unknown kind = %#v", unknownKind)
	}

	// External injection flag does not change immediate triggers for
	// non-movement events.
	for _, kind := range []ActivityKind{ActivityMouseButtonUp, ActivityMouseWheel, ActivityTouch, ActivityPen} {
		got := NewClassifier(ClassifierConfig{}).Classify(InputActivity{Kind: kind, Code: 1, TimestampUs: testBaseUs, Injected: true}, testBaseUs)
		if !got.Takeover || !got.ExternalInjected {
			t.Fatalf("external injected %s = %#v", kind, got)
		}
	}
}

func TestClassifierMovementThresholdWithinWindow(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs}, testBaseUs); got.Takeover || got.Reason != "below_threshold" {
		t.Fatalf("dx=3 = %#v, want below threshold", got)
	}
	// The 150ms boundary is inclusive.
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs + 150_000}, testBaseUs+150_000); !got.Takeover || got.Trigger != TriggerMovement || got.Reason != "movement_threshold" {
		t.Fatalf("dx=1 at 150ms = %#v, want movement takeover", got)
	}
	// Triggering clears the accumulator.
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs + 150_001}, testBaseUs+150_001); got.Takeover {
		t.Fatalf("post-trigger dx=3 = %#v, accumulator not cleared", got)
	}
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs + 160_000}, testBaseUs+160_000); !got.Takeover {
		t.Fatalf("dx=1 after post-trigger dx=3 = %#v, want takeover", got)
	}

	// Event just outside the window resets accumulation.
	window := NewClassifier(ClassifierConfig{})
	if got := window.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("dx=3 triggered: %#v", got)
	}
	if got := window.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs + 150_001}, testBaseUs+150_001); got.Takeover || got.Reason != "below_threshold" {
		t.Fatalf("dx=1 at 150.001ms = %#v, want reset to below threshold", got)
	}
	if got := window.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs + 200_000}, testBaseUs+200_000); !got.Takeover {
		t.Fatalf("dx=3 completing new window = %#v, want takeover", got)
	}

	// Two small events inside the window accumulate; Euclidean distance is used.
	diag := NewClassifier(ClassifierConfig{})
	if got := diag.Classify(InputActivity{Kind: ActivityMouseMove, DX: 2, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("dx=2 triggered: %#v", got)
	}
	if got := diag.Classify(InputActivity{Kind: ActivityMouseMove, DX: 2, TimestampUs: testBaseUs + 100_000}, testBaseUs+100_000); !got.Takeover {
		t.Fatalf("2+2 within 100ms = %#v, want takeover", got)
	}
	if got := NewClassifier(ClassifierConfig{}).Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, DY: 4, TimestampUs: testBaseUs}, testBaseUs); !got.Takeover || got.Trigger != TriggerMovement {
		t.Fatalf("diagonal 3,4 = %#v, want takeover (hypot=5)", got)
	}
	if got := NewClassifier(ClassifierConfig{}).Classify(InputActivity{Kind: ActivityMouseMove, DX: 0, DY: 0, TimestampUs: testBaseUs}, testBaseUs); got.Takeover || got.Reason != "move_zero" {
		t.Fatalf("zero movement = %#v", got)
	}

	// Custom thresholds.
	custom := NewClassifier(ClassifierConfig{MovementThresholdPx: 10, MovementWindowMs: 50})
	if got := custom.Classify(InputActivity{Kind: ActivityMouseMove, DX: 6, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("custom dx=6 triggered: %#v", got)
	}
	if got := custom.Classify(InputActivity{Kind: ActivityMouseMove, DX: 6, TimestampUs: testBaseUs + 50_000}, testBaseUs+50_000); !got.Takeover {
		t.Fatalf("custom 6+6 at 50ms = %#v, want takeover", got)
	}
}

func TestClassifierDoubleEscWindowBoundary(t *testing.T) {
	t.Run("999ms stops", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{})
		first := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		if first.Stop || !first.Takeover || first.Trigger != TriggerKeyDown {
			t.Fatalf("first Esc = %#v", first)
		}
		second := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 999_000}, testBaseUs+999_000)
		if !second.Stop || second.Takeover || second.Trigger != TriggerDoubleEscStop || second.Reason != "double_esc" {
			t.Fatalf("second Esc at 999ms = %#v", second)
		}
		// Stop clears the sequence: the next Esc starts fresh.
		third := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 1_500_000}, testBaseUs+1_500_000)
		if third.Stop || !third.Takeover {
			t.Fatalf("third Esc = %#v", third)
		}
		fourth := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 2_499_000}, testBaseUs+2_499_000)
		if !fourth.Stop {
			t.Fatalf("fourth Esc at +999ms = %#v, want stop", fourth)
		}
	})

	t.Run("1001ms does not stop and restarts sequence", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{})
		_ = c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		late := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 1_001_000}, testBaseUs+1_001_000)
		if late.Stop || !late.Takeover || late.Trigger != TriggerKeyDown {
			t.Fatalf("second Esc at 1001ms = %#v, want non-stop key down", late)
		}
		again := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 2_000_000}, testBaseUs+2_000_000)
		if !again.Stop {
			t.Fatalf("Esc 999ms after restarted sequence = %#v, want stop", again)
		}
	})

	t.Run("other key between Esc presses breaks sequence", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{})
		_ = c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		other := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: testBaseUs + 500_000}, testBaseUs+500_000)
		if other.Stop || !other.Takeover {
			t.Fatalf("other key = %#v", other)
		}
		second := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 1_000_000}, testBaseUs+1_000_000)
		if second.Stop || !second.Takeover {
			t.Fatalf("Esc after other key = %#v, want non-stop key down", second)
		}
	})

	t.Run("key up between Esc presses does not break sequence", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{})
		_ = c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		up := c.Classify(InputActivity{Kind: ActivityKeyUp, Code: KeyCodeEscape, TimestampUs: testBaseUs + 100_000}, testBaseUs+100_000)
		if up.Takeover || up.Stop {
			t.Fatalf("key up = %#v", up)
		}
		second := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 500_000}, testBaseUs+500_000)
		if !second.Stop {
			t.Fatalf("second Esc after key up = %#v, want stop", second)
		}
	})

	t.Run("disabled double Esc still treats Esc as key down", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{DoubleEscDisabled: true})
		first := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		second := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 100_000}, testBaseUs+100_000)
		if first.Stop || second.Stop || !first.Takeover || !second.Takeover {
			t.Fatalf("disabled double Esc = %#v / %#v", first, second)
		}
	})

	t.Run("custom window", func(t *testing.T) {
		c := NewClassifier(ClassifierConfig{DoubleEscWindowMs: 500})
		_ = c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		if got := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 499_000}, testBaseUs+499_000); !got.Stop {
			t.Fatalf("Esc at 499ms with 500ms window = %#v, want stop", got)
		}
		c2 := NewClassifier(ClassifierConfig{DoubleEscWindowMs: 500})
		_ = c2.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs}, testBaseUs)
		if got := c2.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 501_000}, testBaseUs+501_000); got.Stop {
			t.Fatalf("Esc at 501ms with 500ms window = %#v, want no stop", got)
		}
	})
}

func TestClassifierTimestampAnomalyFailsafe(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("baseline move = %#v", got)
	}
	backwards := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: 0x41, TimestampUs: testBaseUs - 1}, testBaseUs)
	if !backwards.Takeover || backwards.Trigger != TriggerFailsafe || backwards.Reason != "timestamp_anomaly_failsafe" {
		t.Fatalf("backwards timestamp = %#v", backwards)
	}
	// Reset after anomaly: normal double-Esc still works.
	if got := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 10_000}, testBaseUs+10_000); !got.Takeover || got.Stop {
		t.Fatalf("Esc after anomaly = %#v", got)
	}
	if got := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 510_000}, testBaseUs+510_000); !got.Stop {
		t.Fatalf("double Esc after anomaly = %#v, want stop", got)
	}

	negative := NewClassifier(ClassifierConfig{}).Classify(InputActivity{Kind: ActivityKeyDown, Code: 1, TimestampUs: -1}, 0)
	if !negative.Takeover || negative.Trigger != TriggerFailsafe || negative.Reason != "timestamp_anomaly_failsafe" {
		t.Fatalf("negative timestamp = %#v", negative)
	}
	future := NewClassifier(ClassifierConfig{}).Classify(
		InputActivity{Kind: ActivityKeyDown, Code: 1, TimestampUs: testBaseUs + maxFutureSkewUs + 1}, testBaseUs)
	if !future.Takeover || future.Trigger != TriggerFailsafe {
		t.Fatalf("future timestamp = %#v", future)
	}
	edge := NewClassifier(ClassifierConfig{}).Classify(
		InputActivity{Kind: ActivityKeyDown, Code: 1, TimestampUs: testBaseUs + maxFutureSkewUs}, testBaseUs)
	if !edge.Takeover || edge.Trigger != TriggerKeyDown {
		t.Fatalf("allowed future skew edge = %#v", edge)
	}
	local := NewClassifier(ClassifierConfig{}).Classify(
		InputActivity{Kind: ActivityKeyDown, Code: 1, TimestampUs: -5, LocalMagic: true}, 0)
	if !local.Ignored || local.Takeover {
		t.Fatalf("local injected negative timestamp = %#v", local)
	}
}

func TestClassifierReset(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs}, testBaseUs); got.Takeover {
		t.Fatalf("dx=3 = %#v", got)
	}
	if got := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 1_000_000}, testBaseUs+1_000_000); got.Stop || !got.Takeover {
		t.Fatalf("Esc = %#v", got)
	}
	c.Reset()
	// Movement accumulator was cleared.
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 3, TimestampUs: testBaseUs + 1_001_000}, testBaseUs+1_001_000); got.Takeover {
		t.Fatalf("dx=3 after Reset = %#v, want below threshold", got)
	}
	if got := c.Classify(InputActivity{Kind: ActivityMouseMove, DX: 1, TimestampUs: testBaseUs + 1_002_000}, testBaseUs+1_002_000); !got.Takeover {
		t.Fatalf("dx=1 after Reset = %#v, want takeover (3+1)", got)
	}
	// Pending Esc was cleared.
	c.Reset()
	if got := c.Classify(InputActivity{Kind: ActivityKeyDown, Code: KeyCodeEscape, TimestampUs: testBaseUs + 2_000_000}, testBaseUs+2_000_000); got.Stop || !got.Takeover {
		t.Fatalf("first Esc after Reset = %#v", got)
	}
}

func TestClassifierConcurrentSafety(t *testing.T) {
	c := NewClassifier(ClassifierConfig{})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				local := i%3 == 0
				got := c.Classify(InputActivity{
					Kind:        ActivityMouseMove,
					DX:          2,
					TimestampUs: int64(g*1000+i) * 1_000_000,
					LocalMagic:  local,
				}, int64(g*1000+i)*1_000_000)
				if local && (!got.Ignored || got.Takeover || got.Stop) {
					t.Errorf("local injection not ignored: %#v", got)
					return
				}
				if got.Takeover && got.Stop {
					t.Errorf("classification set both takeover and stop: %#v", got)
					return
				}
			}
			c.Reset()
		}(g)
	}
	wg.Wait()
}
