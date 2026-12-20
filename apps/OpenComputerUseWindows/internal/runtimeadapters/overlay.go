package runtimeadapters

import (
	"context"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/agentbackend"
)

const overlayShowSchemaVersion = 1

var _ agentbackend.OverlayRuntime = (*AgentRuntimeAdapter)(nil)

// ShowOverlay sends a validated overlay message to the runtime overlay.show
// v0.2 RPC. It is additive and never maps to OS input. A zero delivered count
// means no UI overlay client is connected, so the result honestly reports that
// the message was not displayed (never fabricated as delivered).
func (a *AgentRuntimeAdapter) ShowOverlay(ctx context.Context, msg agentbackend.OverlayMessage) (agentbackend.OverlayResult, error) {
	if a.isClosed() {
		return agentbackend.OverlayResult{}, closedf("adapter is closed")
	}
	normalized, aerr := agentbackend.NormalizeOverlayMessage(msg)
	if aerr != nil {
		return agentbackend.OverlayResult{}, invalidParamsf("invalid overlay message: %s", aerr.Message)
	}
	params := overlayShowParams(normalized)
	raw, err := a.callRaw(ctx, "overlay.show", params)
	if err != nil {
		return agentbackend.OverlayResult{}, err
	}
	obj, err := decodeJSONObject(raw)
	if err != nil {
		return agentbackend.OverlayResult{}, err
	}
	for key := range obj {
		switch key {
		case "ok", "delivered", "version", "id":
		default:
			return agentbackend.OverlayResult{}, malformedf("overlay.show result has an unexpected field")
		}
	}
	ok, present, err := jsonBool(obj, "ok")
	if err != nil || !present || !ok {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result is not ok")
	}
	version, present, err := jsonInt64(obj, "version")
	if err != nil || !present || version != overlayShowSchemaVersion {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an unsupported version")
	}
	delivered, present, err := jsonInt64(obj, "delivered")
	if err != nil || !present || delivered < 0 || delivered > 64 {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid delivered count")
	}
	id, _, err := jsonString(obj, "id")
	if err != nil || len(id) > 128 {
		return agentbackend.OverlayResult{}, malformedf("overlay.show result has an invalid id")
	}
	if normalized.Clear {
		// Runtime omits id for clear; reject an unexpected id as malformed.
		if id != "" {
			return agentbackend.OverlayResult{}, malformedf("overlay.show clear result has an unexpected id")
		}
		if delivered == 0 {
			return agentbackend.OverlayFailedResult(agentbackend.OverlayErrorUIUnavailable, "no overlay UI client is connected"), nil
		}
		return agentbackend.OverlayClearedResult(int(delivered)), nil
	}
	if delivered == 0 {
		return agentbackend.OverlayFailedResult(agentbackend.OverlayErrorUIUnavailable, "no overlay UI client is connected"), nil
	}
	return agentbackend.OverlaySuccessResult(id, int(delivered)), nil
}

func overlayShowParams(msg agentbackend.OverlayMessage) map[string]any {
	if msg.Clear {
		return map[string]any{
			"version": overlayShowSchemaVersion,
			"clear":   true,
		}
	}
	params := map[string]any{
		"version": overlayShowSchemaVersion,
	}
	if msg.Message != nil {
		params["message"] = map[string]any{
			"text":     msg.Message.Text,
			"severity": string(msg.Message.Severity),
			"ttlMs":    msg.Message.TTLMs,
		}
	}
	if len(msg.Graphics) > 0 {
		graphics := make([]any, 0, len(msg.Graphics))
		for _, g := range msg.Graphics {
			item := map[string]any{
				"kind":  string(g.Kind),
				"ttlMs": g.TTLMs,
			}
			if g.Label != "" {
				item["label"] = g.Label
			}
			if g.Anchor != nil {
				anchor := map[string]any{"kind": string(g.Anchor.Kind)}
				if g.Anchor.Kind == agentbackend.OverlayAnchorElement {
					anchor["snapshotId"] = g.Anchor.SnapshotID
					if g.Anchor.ElementIndex != nil {
						anchor["elementIndex"] = *g.Anchor.ElementIndex
					}
				} else {
					if g.Anchor.X != nil {
						anchor["x"] = *g.Anchor.X
					}
					if g.Anchor.Y != nil {
						anchor["y"] = *g.Anchor.Y
					}
					if g.Anchor.X2 != nil && g.Anchor.Y2 != nil {
						anchor["x2"] = *g.Anchor.X2
						anchor["y2"] = *g.Anchor.Y2
					}
				}
				item["anchor"] = anchor
			}
			graphics = append(graphics, item)
		}
		params["graphics"] = graphics
	}
	return params
}
