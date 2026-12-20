package agentbackend

import (
	"context"
	"strings"
	"sync"
	"testing"
)

type overlayAdapter struct {
	*fakeAdapter
	mu       sync.Mutex
	overlays []OverlayMessage
	result   OverlayResult
	err      error
}

func (a *overlayAdapter) ShowOverlay(ctx context.Context, msg OverlayMessage) (OverlayResult, error) {
	a.mu.Lock()
	a.overlays = append(a.overlays, msg)
	result := a.result
	err := a.err
	a.mu.Unlock()
	if err != nil {
		return OverlayResult{}, err
	}
	if result.Status != "" || result.OverlayID != "" || result.Delivered > 0 {
		return result, nil
	}
	return OverlaySuccessResult("ovl-test", 1), nil
}

func (a *overlayAdapter) overlaySnapshot() []OverlayMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]OverlayMessage, len(a.overlays))
	copy(out, a.overlays)
	return out
}

func intPtr(v int) *int { return &v }

func TestNormalizeOverlayMessageValidationAndSanitization(t *testing.T) {
	msg := OverlayMessage{
		Message: &OverlayMessageBody{Text: "hello\nworld \u202e token=abc123"},
		Graphics: []OverlayGraphic{{
			Kind:   OverlayGraphicArrow,
			Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(100), Y: intPtr(200), X2: intPtr(300), Y2: intPtr(400)},
			Label:  "target",
		}, {
			Kind:   OverlayGraphicLabel,
			Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_1", ElementIndex: intPtr(2)},
			Label:  "click here",
		}},
	}
	normalized, aerr := NormalizeOverlayMessage(msg)
	if aerr != nil {
		t.Fatalf("NormalizeOverlayMessage: %v", aerr)
	}
	if normalized.Message.Severity != OverlaySeverityInfo || normalized.Message.TTLMs != OverlayDefaultTTLMs {
		t.Fatalf("defaults not applied: %+v", normalized.Message)
	}
	if strings.Contains(normalized.Message.Text, "abc123") || strings.ContainsRune(normalized.Message.Text, 0x202e) {
		t.Fatalf("message text not sanitized/redacted: %q", normalized.Message.Text)
	}
	if normalized.Graphics[0].TTLMs != OverlayDefaultTTLMs || normalized.Graphics[0].Anchor.X == nil || *normalized.Graphics[0].Anchor.X != 100 {
		t.Fatalf("graphics defaults/anchor not preserved: %+v", normalized.Graphics[0])
	}

	clearMsg, aerr := NormalizeOverlayMessage(OverlayMessage{Clear: true})
	if aerr != nil {
		t.Fatalf("NormalizeOverlayMessage(clear): %v", aerr)
	}
	if !clearMsg.Clear || clearMsg.Message != nil || len(clearMsg.Graphics) != 0 {
		t.Fatalf("normalized clear = %+v", clearMsg)
	}
	cleared := OverlayClearedResult(2)
	if cleared.Status != OverlayResultStatusCleared || cleared.Delivery != DeliveryDelivered || cleared.Delivered != 2 {
		t.Fatalf("cleared result = %+v", cleared)
	}
	if !strings.Contains(cleared.Note, "does not confirm") || !strings.Contains(cleared.Note, "local model overlay cleared") {
		t.Fatalf("cleared note = %q", cleared.Note)
	}

	tooLong := strings.Repeat("x", OverlayMaxTextRunes+1)
	tooManyGraphics := make([]OverlayGraphic, OverlayMaxGraphics+1)
	for i := range tooManyGraphics {
		tooManyGraphics[i] = OverlayGraphic{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(10), Y: intPtr(10)}}
	}
	cases := []struct {
		name string
		msg  OverlayMessage
	}{
		{"empty", OverlayMessage{}},
		{"empty text", OverlayMessage{Message: &OverlayMessageBody{Text: "  "}}},
		{"too long text", OverlayMessage{Message: &OverlayMessageBody{Text: tooLong}}},
		{"bad severity", OverlayMessage{Message: &OverlayMessageBody{Text: "hi", Severity: "critical"}}},
		{"ttl too small", OverlayMessage{Message: &OverlayMessageBody{Text: "hi", TTLMs: OverlayMinTTLMs - 1}}},
		{"ttl too large", OverlayMessage{Message: &OverlayMessageBody{Text: "hi", TTLMs: OverlayMaxTTLMs + 1}}},
		{"too many graphics", OverlayMessage{Graphics: tooManyGraphics}},
		{"bad kind", OverlayMessage{Graphics: []OverlayGraphic{{Kind: "html"}}}},
		{"label missing", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicLabel}}}},
		{"label too long", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Label: strings.Repeat("y", OverlayMaxLabelRunes+1)}}}},
		{"anchor bad kind", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: "screen"}}}}},
		{"element missing snapshot", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, ElementIndex: intPtr(1)}}}}},
		{"element missing index", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_1"}}}}},
		{"element with coords", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_1", ElementIndex: intPtr(1), X: intPtr(1), Y: intPtr(1)}}}}},
		{"coord out of range", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(OverlayCoordMax + 1), Y: intPtr(1)}}}}},
		{"coord negative", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(-1), Y: intPtr(1)}}}}},
		{"partial x2", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicLine, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(1), Y: intPtr(1), X2: intPtr(2)}}}}},
		{"windowPoint with element", OverlayMessage{Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, SnapshotID: "snap_1", X: intPtr(1), Y: intPtr(1)}}}}},
		{"clear with message", OverlayMessage{Clear: true, Message: &OverlayMessageBody{Text: "hi"}}},
		{"clear with graphics", OverlayMessage{Clear: true, Graphics: []OverlayGraphic{{Kind: OverlayGraphicRect, Anchor: &OverlayAnchor{Kind: OverlayAnchorWindowPoint, X: intPtr(1), Y: intPtr(1)}}}}},
	}
	for _, tc := range cases {
		if _, err := NormalizeOverlayMessage(tc.msg); err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		} else if err.Code != CodeInvalidOverlay {
			t.Fatalf("%s: code = %s", tc.name, err.Code)
		}
	}
}

func TestValidateOverlayAnchorsAgainstLatestObservation(t *testing.T) {
	obs := &Observation{
		SnapshotID: "snap_latest",
		Elements:   []ObservationElement{{Index: 4}},
	}
	okMsg := OverlayMessage{Graphics: []OverlayGraphic{{
		Kind:   OverlayGraphicArrow,
		Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_latest", ElementIndex: intPtr(4)},
	}}}
	if err := ValidateOverlayAnchors(okMsg, obs); err != nil {
		t.Fatalf("valid anchor rejected: %v", err)
	}
	if err := ValidateOverlayAnchors(okMsg, nil); err == nil {
		t.Fatal("anchor without observation must be rejected")
	}
	stale := OverlayMessage{Graphics: []OverlayGraphic{{
		Kind:   OverlayGraphicArrow,
		Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_old", ElementIndex: intPtr(4)},
	}}}
	if err := ValidateOverlayAnchors(stale, obs); err == nil {
		t.Fatal("stale snapshotId must be rejected")
	}
	missing := OverlayMessage{Graphics: []OverlayGraphic{{
		Kind:   OverlayGraphicArrow,
		Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_latest", ElementIndex: intPtr(99)},
	}}}
	if err := ValidateOverlayAnchors(missing, obs); err == nil {
		t.Fatal("unobserved elementIndex must be rejected")
	}
	if err := ValidateOverlayAnchors(OverlayMessage{Clear: true}, nil); err != nil {
		t.Fatalf("clear must not require anchors: %v", err)
	}
}

func TestBackendOverlayFlowContinuesTurnWithoutInputAction(t *testing.T) {
	var adapterRef *overlayAdapter
	var mu sync.Mutex
	var seenResults []*OverlayResult
	b, fakeAdapterRef, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Adapter = &overlayAdapter{fakeAdapter: a}
		adapterRef = o.Adapter.(*overlayAdapter)
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          "snap_obs",
				ObservationRevision: 1,
				GeometryRevision:    1,
				Elements:            []ObservationElement{{Index: 5}},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			if call == 0 {
				return ProviderTurn{Overlay: &OverlayMessage{
					Message: &OverlayMessageBody{Text: "click the search button", Severity: OverlaySeverityNotice, TTLMs: 2000},
					Graphics: []OverlayGraphic{{
						Kind:   OverlayGraphicArrow,
						Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_obs", ElementIndex: intPtr(5)},
						Label:  "here",
					}},
				}}, nil
			}
			mu.Lock()
			for _, item := range req.Context {
				if item.Kind == ContextOverlayResult {
					seenResults = append(seenResults, item.OverlayResult)
				}
			}
			mu.Unlock()
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "show me where to click"); err != nil {
		t.Fatal(err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if calls := fakeAdapterRef.snapshotCalls(); len(calls.actions) != 0 {
		t.Fatalf("overlay must not submit OS input actions: %+v", calls.actions)
	}
	overlays := adapterRef.overlaySnapshot()
	if len(overlays) != 1 || overlays[0].Message == nil || overlays[0].Message.Text != "click the search button" {
		t.Fatalf("overlay not dispatched: %+v", overlays)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seenResults) != 1 {
		t.Fatalf("expected exactly one overlay_result context item, got %d", len(seenResults))
	}
	r := seenResults[0]
	if r.Status != OverlayResultStatusShown || r.Delivery != DeliveryDelivered || r.Delivered != 1 {
		t.Fatalf("unexpected overlay result: %+v", r)
	}
	if !strings.Contains(strings.ToLower(r.Note), "does not confirm") {
		t.Fatalf("overlay result note must not imply user acknowledgment: %q", r.Note)
	}
	st := b.Status()
	if st.Usage.ActionsSubmitted != 0 || st.Usage.ProviderSteps < 2 {
		t.Fatalf("unexpected usage: %+v", st.Usage)
	}
}

func TestBackendOverlayRejectsInvalidStaleAndUnsupported(t *testing.T) {
	var adapterRef *overlayAdapter
	var mu sync.Mutex
	var seen []OverlayResult
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Adapter = &overlayAdapter{fakeAdapter: a}
		adapterRef = o.Adapter.(*overlayAdapter)
		a.observeFn = func(ctx context.Context, req ObserveRequest, call int) (Observation, error) {
			return Observation{
				SnapshotID:          "snap_obs",
				ObservationRevision: 1,
				GeometryRevision:    1,
				Elements:            []ObservationElement{{Index: 1}},
			}, nil
		}
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			mu.Lock()
			seen = nil
			for _, item := range req.Context {
				if item.Kind == ContextOverlayResult && item.OverlayResult != nil {
					seen = append(seen, *item.OverlayResult)
				}
			}
			mu.Unlock()
			switch call {
			case 0:
				return ProviderTurn{Overlay: &OverlayMessage{Message: &OverlayMessageBody{Text: strings.Repeat("x", OverlayMaxTextRunes+1)}}}, nil
			case 1:
				return ProviderTurn{Overlay: &OverlayMessage{Graphics: []OverlayGraphic{{
					Kind:   OverlayGraphicRect,
					Anchor: &OverlayAnchor{Kind: OverlayAnchorElement, SnapshotID: "snap_obs", ElementIndex: intPtr(9)},
				}}}}, nil
			default:
				return ProviderTurn{FinalAnswer: "handled"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "try overlay"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if len(adapterRef.overlaySnapshot()) != 0 {
		t.Fatalf("invalid/stale overlays must not reach adapter")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("expected rejected overlay results in context, got %+v", seen)
	}
	if seen[0].Status != OverlayResultStatusRejected || seen[0].ErrorCode != OverlayErrorInvalid {
		t.Fatalf("invalid overlay result = %+v", seen[0])
	}
	if seen[1].Status != OverlayResultStatusRejected || seen[1].ErrorCode != OverlayErrorInvalidAnchor {
		t.Fatalf("stale anchor result = %+v", seen[1])
	}
	// Rejected results also must never imply user acknowledgment.
	for _, r := range seen {
		if strings.Contains(r.Note, "acknowledged") && !strings.Contains(r.Note, "does not") {
			t.Fatalf("rejected result implies acknowledgment: %+v", r)
		}
	}
}

func TestBackendOverlayUnsupportedAdapterAndPerTurnLimit(t *testing.T) {
	var mu sync.Mutex
	var seen []OverlayResult
	b, _, _, results := newTestBackend(t, func(o *Options, _ *fakeAdapter, p *fakeProvider) {
		// Default fakeAdapter does not implement OverlayRuntime.
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			for _, item := range req.Context {
				if item.Kind == ContextOverlayResult && item.OverlayResult != nil {
					mu.Lock()
					seen = append(seen, *item.OverlayResult)
					mu.Unlock()
				}
			}
			if call == 0 {
				return ProviderTurn{Overlay: &OverlayMessage{Message: &OverlayMessageBody{Text: "hello"}}}, nil
			}
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "overlay unsupported"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	mu.Lock()
	if len(seen) != 1 || seen[0].ErrorCode != OverlayErrorUIUnavailable {
		t.Fatalf("unsupported adapter result = %+v", seen)
	}
	mu.Unlock()

	// Excess overlay messages in one turn fail with a bounded error.
	b2, _, _, results2 := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Adapter = &overlayAdapter{fakeAdapter: a}
		o.MaxSteps = 32
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{Overlay: &OverlayMessage{Message: &OverlayMessageBody{Text: "again"}}}, nil
		}
	})
	if err := b2.SubmitInput(context.Background(), "spam overlay"); err != nil {
		t.Fatal(err)
	}
	failed := waitResult(t, results2, "failed", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if failed.Error == nil || failed.Error.Code != CodeInvalidOverlay {
		t.Fatalf("expected invalid overlay limit failure, got %+v", failed.Error)
	}
}

func TestBackendOverlayClearFlowWithoutInputActionOrConsent(t *testing.T) {
	var adapterRef *overlayAdapter
	var mu sync.Mutex
	var seen []OverlayResult
	b, fakeAdapterRef, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Adapter = &overlayAdapter{
			fakeAdapter: a,
			result:      OverlayResult{Status: OverlayResultStatusCleared, Delivered: 2},
		}
		adapterRef = o.Adapter.(*overlayAdapter)
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			mu.Lock()
			for _, item := range req.Context {
				if item.Kind == ContextOverlayResult && item.OverlayResult != nil {
					seen = append(seen, *item.OverlayResult)
				}
			}
			mu.Unlock()
			if call == 0 {
				return ProviderTurn{Overlay: &OverlayMessage{Clear: true}}, nil
			}
			return ProviderTurn{FinalAnswer: "done"}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "clear overlay"); err != nil {
		t.Fatal(err)
	}
	res := waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	if res.FinalAnswer != "done" {
		t.Fatalf("final answer = %q", res.FinalAnswer)
	}
	if calls := fakeAdapterRef.snapshotCalls(); len(calls.actions) != 0 {
		t.Fatalf("overlay clear must not submit OS input actions: %+v", calls.actions)
	}
	overlays := adapterRef.overlaySnapshot()
	if len(overlays) != 1 || !overlays[0].Clear || overlays[0].Message != nil || len(overlays[0].Graphics) != 0 {
		t.Fatalf("clear overlay not dispatched: %+v", overlays)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("expected exactly one overlay_result context item, got %d", len(seen))
	}
	r := seen[0]
	if r.Status != OverlayResultStatusCleared || r.Delivery != DeliveryDelivered || r.Delivered != 2 {
		t.Fatalf("unexpected cleared result: %+v", r)
	}
	if !strings.Contains(strings.ToLower(r.Note), "does not confirm") || !strings.Contains(r.Note, "cleared") {
		t.Fatalf("cleared result note must not imply user acknowledgment: %q", r.Note)
	}
	st := b.Status()
	if st.Usage.ActionsSubmitted != 0 || st.Usage.ProviderSteps < 2 {
		t.Fatalf("unexpected usage: %+v", st.Usage)
	}
}

func TestNormalizeOverlayMessageIDRevisionAndIdempotency(t *testing.T) {
	id64 := strings.Repeat("a", OverlayMaxMessageIDChars)
	key64 := strings.Repeat("k", OverlayMaxIdempotencyKeyChars)

	valid := []struct {
		name    string
		msg     OverlayMessage
		wantID  string
		wantRev int
		wantKey string
	}{
		{"id only", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg_1.a-b"}, "msg_1.a-b", 0, ""},
		{"id and min revision", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg-1", Revision: intPtr(1)}, "msg-1", 1, ""},
		{"id and max revision", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg-1", Revision: intPtr(OverlayMaxRevision)}, "msg-1", OverlayMaxRevision, ""},
		{"boundary lengths", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: id64, Revision: intPtr(2), IdempotencyKey: key64}, id64, 2, key64},
		{"idempotency key only", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: "retry:1._-A"}, "", 0, "retry:1._-A"},
	}
	for _, tc := range valid {
		normalized, aerr := NormalizeOverlayMessage(tc.msg)
		if aerr != nil {
			t.Fatalf("%s: NormalizeOverlayMessage: %v", tc.name, aerr)
		}
		if normalized.ID != tc.wantID || normalized.IdempotencyKey != tc.wantKey {
			t.Fatalf("%s: normalized id/key = %q/%q", tc.name, normalized.ID, normalized.IdempotencyKey)
		}
		if tc.wantRev == 0 {
			if normalized.Revision != nil {
				t.Fatalf("%s: expected omitted revision, got %d", tc.name, *normalized.Revision)
			}
		} else if normalized.Revision == nil || *normalized.Revision != tc.wantRev {
			t.Fatalf("%s: normalized revision = %v, want %d", tc.name, normalized.Revision, tc.wantRev)
		}
		if tc.wantID != "" && normalized.Revision != nil && tc.msg.Revision == normalized.Revision {
			t.Fatalf("%s: normalized revision pointer must be copied", tc.name)
		}
	}

	invalid := []struct {
		name string
		msg  OverlayMessage
	}{
		{"id too long", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: strings.Repeat("a", OverlayMaxMessageIDChars+1)}},
		{"id space", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "bad id"}},
		{"id colon", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "bad:id"}},
		{"id slash", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "bad/id"}},
		{"id newline", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "bad\nid"}},
		{"id non-ascii", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "m\u00e9"}},
		{"id reserved ovl- prefix", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "ovl-1"}},
		{"id reserved ovl- only", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "ovl-"}},
		{"revision zero", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg-1", Revision: intPtr(0)}},
		{"revision negative", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg-1", Revision: intPtr(-1)}},
		{"revision too large", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, ID: "msg-1", Revision: intPtr(OverlayMaxRevision + 1)}},
		{"revision without id", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, Revision: intPtr(1)}},
		{"idempotency key too long", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: strings.Repeat("k", OverlayMaxIdempotencyKeyChars+1)}},
		{"idempotency key space", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: "bad key"}},
		{"idempotency key slash", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: "bad/key"}},
		{"idempotency key non-ascii", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: "k\u00e9y"}},
		{"idempotency key control", OverlayMessage{Message: &OverlayMessageBody{Text: "hi"}, IdempotencyKey: "bad\nkey"}},
		{"clear with id", OverlayMessage{Clear: true, ID: "msg-1"}},
		{"clear with revision", OverlayMessage{Clear: true, Revision: intPtr(1)}},
		{"clear with idempotency key", OverlayMessage{Clear: true, IdempotencyKey: "retry:1"}},
		{"clear with all additive fields", OverlayMessage{Clear: true, ID: "msg-1", Revision: intPtr(1), IdempotencyKey: "retry:1"}},
	}
	for _, tc := range invalid {
		if _, err := NormalizeOverlayMessage(tc.msg); err == nil {
			t.Fatalf("%s: expected validation error", tc.name)
		} else if err.Code != CodeInvalidOverlay {
			t.Fatalf("%s: code = %s", tc.name, err.Code)
		}
	}
}

func TestOverlayResultHelpersAreHonestAndBounded(t *testing.T) {
	dup := OverlayDeliveredResult("msg-1", 2, 3, true)
	if dup.OverlayID != "msg-1" || dup.Status != OverlayResultStatusShown || dup.Delivery != DeliveryDelivered ||
		dup.Delivered != 2 || dup.Revision != 3 || !dup.Duplicate {
		t.Fatalf("duplicate result = %+v", dup)
	}
	if !strings.Contains(dup.Note, "idempotent") || !strings.Contains(dup.Note, "no new overlay notification") ||
		!strings.Contains(dup.Note, "does not confirm") {
		t.Fatalf("duplicate note = %q", dup.Note)
	}
	rendered := OverlayDeliveredResult("msg-1", 2, 4, false)
	if rendered.Duplicate || rendered.Revision != 4 || rendered.Note != OverlayRenderedResultNote {
		t.Fatalf("rendered result = %+v", rendered)
	}
	conflict := OverlayConflictResult(OverlayErrorRevisionConflict, "fixed conflict message", 7)
	if conflict.Status != OverlayResultStatusRejected || conflict.Delivery != DeliveryNotStarted ||
		conflict.ErrorCode != OverlayErrorRevisionConflict || conflict.CurrentRevision != 7 ||
		conflict.ErrorMessage != "fixed conflict message" {
		t.Fatalf("conflict result = %+v", conflict)
	}
	withSecret := conflict
	withSecret.ErrorMessage = "secret raw message text"
	if s := withSecret.String(); strings.Contains(s, "secret") || strings.Contains(s, "raw message") {
		t.Fatalf("String leaked error text: %q", s)
	}
}

type overlayScriptedAdapter struct {
	*fakeAdapter
	mu       sync.Mutex
	overlays []OverlayMessage
	results  []OverlayResult
}

func (a *overlayScriptedAdapter) ShowOverlay(ctx context.Context, msg OverlayMessage) (OverlayResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	index := len(a.overlays)
	a.overlays = append(a.overlays, msg)
	if index < len(a.results) {
		return a.results[index], nil
	}
	return OverlaySuccessResult("ovl-test", 1), nil
}

func (a *overlayScriptedAdapter) overlaySnapshot() []OverlayMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]OverlayMessage, len(a.overlays))
	copy(out, a.overlays)
	return out
}

func TestBackendOverlayDispatchPreservesRevisionDuplicateAndConflict(t *testing.T) {
	var adapterRef *overlayScriptedAdapter
	var mu sync.Mutex
	var seen []OverlayResult
	b, fakeAdapterRef, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		scripted := &overlayScriptedAdapter{
			fakeAdapter: a,
			results: []OverlayResult{
				OverlayDeliveredResult("msg-1", 2, 4, true),
				OverlayConflictResult(OverlayErrorRevisionConflict, "overlay revision conflict", 7),
			},
		}
		o.Adapter = scripted
		adapterRef = scripted
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			mu.Lock()
			seen = nil
			for _, item := range req.Context {
				if item.Kind == ContextOverlayResult && item.OverlayResult != nil {
					seen = append(seen, *item.OverlayResult)
				}
			}
			mu.Unlock()
			switch call {
			case 0:
				return ProviderTurn{Overlay: &OverlayMessage{
					Message:        &OverlayMessageBody{Text: "step 1"},
					ID:             "msg-1",
					Revision:       intPtr(3),
					IdempotencyKey: "retry:1",
				}}, nil
			case 1:
				return ProviderTurn{Overlay: &OverlayMessage{
					Message:  &OverlayMessageBody{Text: "step 2"},
					ID:       "msg-1",
					Revision: intPtr(4),
				}}, nil
			default:
				return ProviderTurn{FinalAnswer: "handled"}, nil
			}
		}
	})
	if err := b.SubmitInput(context.Background(), "update overlay"); err != nil {
		t.Fatal(err)
	}
	waitResult(t, results, "completed", func(res TurnResult) bool {
		return res.Status == TurnStatusCompleted
	})
	overlays := adapterRef.overlaySnapshot()
	if len(overlays) != 2 {
		t.Fatalf("overlay calls = %+v", overlays)
	}
	if overlays[0].ID != "msg-1" || overlays[0].Revision == nil || *overlays[0].Revision != 3 || overlays[0].IdempotencyKey != "retry:1" {
		t.Fatalf("first overlay message = %+v", overlays[0])
	}
	if overlays[1].ID != "msg-1" || overlays[1].Revision == nil || *overlays[1].Revision != 4 {
		t.Fatalf("second overlay message = %+v", overlays[1])
	}
	if calls := fakeAdapterRef.snapshotCalls(); len(calls.actions) != 0 {
		t.Fatalf("overlay dispatch must not submit OS input actions: %+v", calls.actions)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("expected two overlay_result entries, got %+v", seen)
	}
	if seen[0].Status != OverlayResultStatusShown || seen[0].Revision != 4 || !seen[0].Duplicate ||
		seen[0].OverlayID != "msg-1" || seen[0].Note != OverlayDuplicateResultNote {
		t.Fatalf("duplicate result not preserved: %+v", seen[0])
	}
	if !strings.Contains(seen[0].Note, "no new overlay notification") || !strings.Contains(seen[0].Note, "does not confirm") {
		t.Fatalf("duplicate note = %q", seen[0].Note)
	}
	if seen[1].Status != OverlayResultStatusRejected || seen[1].Delivery != DeliveryNotStarted ||
		seen[1].ErrorCode != OverlayErrorRevisionConflict || seen[1].CurrentRevision != 7 ||
		seen[1].ErrorMessage != "overlay revision conflict" {
		t.Fatalf("conflict result not preserved: %+v", seen[1])
	}
	if seen[1].ErrorCode == OverlayErrorInvalid || seen[1].ErrorCode == OverlayErrorRuntime {
		t.Fatalf("conflict must not collapse to generic overlay error: %+v", seen[1])
	}
	if st := b.Status(); st.Usage.ActionsSubmitted != 0 || st.Usage.ProviderSteps < 3 {
		t.Fatalf("unexpected usage: %+v", st.Usage)
	}
}

func TestBackendOverlayClearCountsTowardTurnLimit(t *testing.T) {
	b, _, _, results := newTestBackend(t, func(o *Options, a *fakeAdapter, p *fakeProvider) {
		o.Adapter = &overlayAdapter{fakeAdapter: a}
		o.MaxSteps = 32
		p.fn = func(ctx context.Context, req ProviderRequest, call int) (ProviderTurn, error) {
			return ProviderTurn{Overlay: &OverlayMessage{Clear: true}}, nil
		}
	})
	if err := b.SubmitInput(context.Background(), "spam clear"); err != nil {
		t.Fatal(err)
	}
	failed := waitResult(t, results, "failed", func(res TurnResult) bool {
		return res.Status == TurnStatusFailed
	})
	if failed.Error == nil || failed.Error.Code != CodeInvalidOverlay {
		t.Fatalf("expected invalid overlay limit failure, got %+v", failed.Error)
	}
}
