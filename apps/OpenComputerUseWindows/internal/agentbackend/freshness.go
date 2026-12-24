package agentbackend

import "time"

const initialCaptureEpoch uint64 = 1

// observationBaseline is the ordering watermark of the latest accepted
// observation. It contains only bounded metadata already present in the
// runtime protocol; no observation text/elements/image bytes are retained.
type observationBaseline struct {
	snapshotID       string
	revision         int64
	observedAt       time.Time
	geometryRevision int64
	scope            string
	windowID         int64
	boundWindowID    int64
}

// frameBaseline is the ordering watermark of the latest accepted frame.
type frameBaseline struct {
	frameID      uint64
	ptsUs        int64
	capturedAtUs int64
}

// observationWatermark owns the per-turn cause/epoch watermark that marks
// which write action an accepted observation or frame follows and rejects
// old/late captures as post-action evidence. It never mutates the runtime
// wire protocol; metadata is attached only to in-memory Observation/ImageRef
// model context.
type observationWatermark struct {
	epoch uint64

	baseline      *observationBaseline
	frameBaseline *frameBaseline

	causeActionID       string
	causeActive         bool
	actionBaseline      *observationBaseline
	actionFrameBaseline *frameBaseline

	now                      func() time.Time
	actionDispatchedAt       time.Time
	freshObservationRecorded bool
	observationFresh         time.Duration

	staleObservationsDropped int
	staleFramesDropped       int
}

func newObservationWatermark() observationWatermark {
	return newObservationWatermarkWithNow(time.Now)
}

func newObservationWatermarkWithNow(now func() time.Time) observationWatermark {
	if now == nil {
		now = time.Now
	}
	return observationWatermark{epoch: initialCaptureEpoch, now: now}
}

func (w *observationWatermark) currentTime() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// newSource advances the epoch when the model establishes a new observation
// source/session (for example observe_window selection or refresh). It clears
// any previous action cause because the next observation belongs to the new
// source rather than the old action path.
func (w *observationWatermark) newSource() {
	if w.epoch == 0 {
		w.epoch = initialCaptureEpoch
	}
	w.epoch++
	w.causeActionID = ""
	w.causeActive = false
	w.actionBaseline = nil
	w.actionFrameBaseline = nil
	w.actionDispatchedAt = time.Time{}
	w.freshObservationRecorded = false
}

// recordWriteAction advances the epoch and pending cause after a write action
// was dispatched/completed. The pre-action baselines are kept so a later
// observation/frame is only attributed to the action when it is actually newer
// than what the model already saw.
func (w *observationWatermark) recordWriteAction(actionID string) {
	if w.epoch == 0 {
		w.epoch = initialCaptureEpoch
	}
	w.epoch++
	w.causeActionID = actionID
	w.causeActive = true
	w.actionBaseline = cloneObservationBaseline(w.baseline)
	w.actionFrameBaseline = cloneFrameBaseline(w.frameBaseline)
	w.actionDispatchedAt = w.currentTime()
	w.freshObservationRecorded = false
}

func cloneObservationBaseline(in *observationBaseline) *observationBaseline {
	if in == nil {
		return nil
	}
	copied := *in
	return &copied
}

func cloneFrameBaseline(in *frameBaseline) *frameBaseline {
	if in == nil {
		return nil
	}
	copied := *in
	return &copied
}

func observationBaselineFrom(obs *Observation) *observationBaseline {
	if obs == nil {
		return nil
	}
	return &observationBaseline{
		snapshotID:       obs.SnapshotID,
		revision:         obs.ObservationRevision,
		observedAt:       obs.ObservedAt,
		geometryRevision: obs.GeometryRevision,
		scope:            obs.Scope,
		windowID:         obs.WindowID,
		boundWindowID:    obs.BoundWindowID,
	}
}

func frameBaselineFrom(ref *ImageRef) *frameBaseline {
	if ref == nil {
		return nil
	}
	return &frameBaseline{
		frameID:      ref.FrameID,
		ptsUs:        ref.PTSus,
		capturedAtUs: ref.CapturedAtUs,
	}
}

// observationOrdering returns 1 when obs is newer than prev, -1 when it is
// older, and 0 when the metadata cannot prove either ordering. Revision is
// authoritative when it differs; timestamps and distinct snapshot IDs cover
// adapters (including native input guards) that omit revision metadata.
func observationOrdering(prev *observationBaseline, obs *Observation) int {
	if obs == nil {
		return -1
	}
	if prev == nil {
		return 1
	}
	if obs.ObservationRevision > prev.revision {
		return 1
	}
	if obs.ObservationRevision < prev.revision {
		return -1
	}
	if !obs.ObservedAt.IsZero() && !prev.observedAt.IsZero() {
		if obs.ObservedAt.After(prev.observedAt) {
			return 1
		}
		if obs.ObservedAt.Before(prev.observedAt) {
			return -1
		}
	}
	if obs.SnapshotID != "" && prev.snapshotID != "" && obs.SnapshotID != prev.snapshotID {
		return 1
	}
	return 0
}

// frameOrdering returns 1 when ref is newer than prev, -1 when it is older,
// and 0 when the available frame metadata cannot establish ordering.
func frameOrdering(prev *frameBaseline, ref *ImageRef) int {
	if ref == nil {
		return -1
	}
	if prev == nil {
		return 1
	}
	next := frameBaselineFrom(ref)
	if prev.capturedAtUs != 0 && next.capturedAtUs != 0 {
		if next.capturedAtUs > prev.capturedAtUs {
			return 1
		}
		if next.capturedAtUs < prev.capturedAtUs {
			return -1
		}
	}
	if prev.ptsUs != 0 && next.ptsUs != 0 {
		if next.ptsUs > prev.ptsUs {
			return 1
		}
		if next.ptsUs < prev.ptsUs {
			return -1
		}
	}
	if prev.frameID != 0 && next.frameID != 0 {
		if next.frameID > prev.frameID {
			return 1
		}
		if next.frameID < prev.frameID {
			return -1
		}
	}
	return 0
}

// stampObservation attaches current freshness metadata to obs. Accepted
// observations advance the baseline; stale old/late observations are marked
// Stale and never update the baseline or become post-action evidence.
func (w *observationWatermark) stampObservation(obs *Observation) {
	if obs == nil {
		return
	}
	if w.epoch == 0 {
		w.epoch = initialCaptureEpoch
	}
	obs.CaptureEpoch = w.epoch
	obs.AfterActionID = ""
	obs.ObservedAfterAction = false
	obs.Stale = false

	order := observationOrdering(w.baseline, obs)
	if w.causeActive {
		actionOrder := observationOrdering(w.actionBaseline, obs)
		if actionOrder <= 0 || order < 0 {
			obs.Stale = true
			w.staleObservationsDropped++
			w.markImageStale(obs.Image)
			return
		}
		obs.AfterActionID = w.causeActionID
		obs.ObservedAfterAction = true
		if !w.freshObservationRecorded {
			w.freshObservationRecorded = true
			if !w.actionDispatchedAt.IsZero() {
				elapsed := w.currentTime().Sub(w.actionDispatchedAt)
				if elapsed < 0 {
					elapsed = 0
				}
				w.observationFresh = elapsed
			}
		}
	} else if order < 0 {
		obs.Stale = true
		w.staleObservationsDropped++
		w.markImageStale(obs.Image)
		return
	}

	w.baseline = observationBaselineFrom(obs)
	if obs.Image != nil {
		w.stampImage(obs.Image)
	}
}

// stampContextImages attaches freshness metadata to the frames of one image
// context item. When parentStale is true every frame inherits the stale mark.
func (w *observationWatermark) stampContextImages(item *ContextItem, parentStale bool) {
	if item == nil {
		return
	}
	for i := range item.Images {
		if parentStale {
			w.markImageStale(&item.Images[i])
			w.staleFramesDropped++
			continue
		}
		w.stampImage(&item.Images[i])
	}
}

// stampImage attaches freshness metadata to ref. Frames accepted after a write
// action must be newer than both the latest accepted frame and the pre-action
// frame baseline; otherwise they are marked Stale so native input cannot use
// an older screenshot as the current frame.
func (w *observationWatermark) stampImage(ref *ImageRef) {
	if ref == nil {
		return
	}
	if w.epoch == 0 {
		w.epoch = initialCaptureEpoch
	}
	ref.CaptureEpoch = w.epoch
	ref.AfterActionID = ""
	ref.ObservedAfterAction = false
	ref.Stale = false

	order := frameOrdering(w.frameBaseline, ref)
	if w.causeActive {
		actionOrder := frameOrdering(w.actionFrameBaseline, ref)
		if actionOrder <= 0 || order < 0 {
			ref.Stale = true
			w.staleFramesDropped++
			return
		}
		ref.AfterActionID = w.causeActionID
		ref.ObservedAfterAction = true
	} else if order < 0 {
		ref.Stale = true
		w.staleFramesDropped++
		return
	}
	w.frameBaseline = frameBaselineFrom(ref)
}

func (w *observationWatermark) markImageStale(ref *ImageRef) {
	if ref == nil {
		return
	}
	if w.epoch == 0 {
		w.epoch = initialCaptureEpoch
	}
	ref.CaptureEpoch = w.epoch
	ref.AfterActionID = ""
	ref.ObservedAfterAction = false
	ref.Stale = true
}

// reportMetrics copies bounded freshness counters and the first accepted
// post-action observation latency into the turn metrics.
func (w *observationWatermark) reportMetrics(metrics *TurnMetrics) {
	if w == nil || metrics == nil {
		return
	}
	metrics.StaleObservationsDropped += w.staleObservationsDropped
	metrics.StaleFramesDropped += w.staleFramesDropped
	if w.observationFresh > 0 {
		metrics.ObservationFreshMs = roundMillis(durationMillis(w.observationFresh))
	}
}

// actionDispatchedResult reports whether an action result proves the action
// reached the runtime/input path. Denied, cancelled and failed not_started
// actions do not advance the post-action freshness watermark.
func actionDispatchedResult(result ActionResult) bool {
	switch result.Delivery {
	case DeliveryDelivered, DeliveryPartial, DeliveryUnknown:
		return true
	}
	return result.Status == ActionStatusDelivered
}
