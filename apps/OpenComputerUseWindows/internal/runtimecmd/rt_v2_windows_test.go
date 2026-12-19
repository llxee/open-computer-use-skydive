//go:build windows

package runtimecmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func initializeV2Params(version string) map[string]any {
	return map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]any{
			"experimental": map[string]any{
				Profile: map[string]any{"specVersion": version},
			},
		},
		"clientInfo": map[string]any{"name": "v2-test", "version": "1"},
	}
}

func startV2Session(t *testing.T, h *rtTestHarness) map[string]any {
	t.Helper()
	id := h.send("session.start", map[string]any{"commandId": "s1"})
	result, ok := h.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatalf("session.start result is not an object")
	}
	return result
}

func jsonMap(t *testing.T, value any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal value: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal value: %v", err)
	}
	return out
}

func TestV2NegotiateAndCapabilities(t *testing.T) {
	h2 := newRTTestHarness(t)
	initID := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	initResult, ok := h2.peer.waitResult(t, initID).(map[string]any)
	if !ok {
		t.Fatalf("initialize result is not an object")
	}
	caps := initResult["capabilities"].(map[string]any)
	experimental := caps["experimental"].(map[string]any)
	profile := experimental[Profile].(map[string]any)
	if profile["specVersion"] != rtproto.SpecVersionV2 {
		t.Fatalf("v0.2 initialize specVersion = %v", profile["specVersion"])
	}
	ext, ok := profile["extensions"].(map[string]any)
	if !ok || ext["specVersion"] != rtproto.SpecVersionV2 {
		t.Fatalf("v0.2 initialize extensions missing or wrong version: %#v", profile["extensions"])
	}
	if _, ok := ext["media"]; !ok {
		t.Fatalf("v0.2 extensions missing media contract")
	}

	startResult := startV2Session(t, h2)
	startCaps := startResult["capabilities"].(map[string]any)
	if startCaps["specVersion"] != rtproto.SpecVersionV2 {
		t.Fatalf("v0.2 session capabilities specVersion = %v", startCaps["specVersion"])
	}

	h1 := newRTTestHarness(t)
	init1ID := h1.send("initialize", initializeParams())
	init1Result, ok := h1.peer.waitResult(t, init1ID).(map[string]any)
	if !ok {
		t.Fatalf("v0.1 initialize result is not an object")
	}
	caps1 := init1Result["capabilities"].(map[string]any)
	profile1 := caps1["experimental"].(map[string]any)[Profile].(map[string]any)
	if profile1["specVersion"] != rtproto.SpecVersionV1 {
		t.Fatalf("v0.1 initialize specVersion = %v", profile1["specVersion"])
	}
	if _, ok := profile1["extensions"]; ok {
		t.Fatalf("v0.1 capabilities unexpectedly contain v0.2 extensions")
	}

	h3 := newRTTestHarness(t)
	errID := h3.send("initialize", initializeV2Params("0.3"))
	rtErr := h3.peer.waitError(t, errID)
	if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_version" || rtErr.Message != "Unsupported profile specVersion" {
		t.Fatalf("unsupported specVersion error = %#v", rtErr)
	}
}

func TestV2ObserveTextAdditiveOnly(t *testing.T) {
	fake := newFakeObsState()
	fake.elements[0]["name"] = "IPv4 地址"
	fake.elements[0]["value"] = "192.0.2.128"
	fake.install(t)

	h1 := newRTTestHarness(t)
	h1.initAndStart()
	obs1 := h1.observe(100)
	if _, ok := obs1["text"]; ok {
		t.Fatalf("v0.1 observe unexpectedly included v0.2 text: %#v", obs1["text"])
	}
	el1 := obs1["elements"].([]map[string]any)[0]
	if _, ok := el1["name"]; ok {
		t.Fatalf("v0.1 observe unexpectedly exposed element name: %#v", el1)
	}

	h2 := newRTTestHarness(t)
	init2ID := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	if _, ok := h2.peer.waitResult(t, init2ID).(map[string]any); !ok {
		t.Fatalf("v0.2 initialize result is not an object")
	}
	startV2Session(t, h2)
	id := h2.send("observe", map[string]any{"windowId": 100})
	obs2, ok := h2.peer.waitResult(t, id).(map[string]any)
	if !ok {
		t.Fatalf("v0.2 observe result is not an object")
	}
	text, ok := obs2["text"].(string)
	if !ok || !strings.Contains(text, "192.0.2.128") || !strings.Contains(text, "IPv4 地址") {
		t.Fatalf("v0.2 observe text = %#v, want rendered element name/value", obs2["text"])
	}
	el2 := obs2["elements"].([]map[string]any)[0]
	if _, ok := el2["name"]; ok {
		t.Fatalf("v0.2 observe wire element unexpectedly includes raw name: %#v", el2)
	}
	if _, ok := el2["value"]; ok {
		t.Fatalf("v0.2 observe wire element unexpectedly includes raw value: %#v", el2)
	}
}

func TestV2MethodsGatedAndConfigurePull(t *testing.T) {
	h1 := newRTTestHarness(t)
	init1ID := h1.send("initialize", initializeParams())
	h1.peer.waitResult(t, init1ID)
	for _, method := range []string{"media.configure", "images.pull"} {
		id := h1.send(method, map[string]any{})
		rtErr := h1.peer.waitError(t, id)
		if rtErr == nil || rtErr.OcuCode != "protocol/unsupported_method" {
			t.Fatalf("v0.1 %s error = %#v, want unsupported_method", method, rtErr)
		}
	}

	h2 := newRTTestHarness(t)
	init2ID := h2.send("initialize", initializeV2Params(rtproto.SpecVersionV2))
	h2.peer.waitResult(t, init2ID)
	startV2Session(t, h2)

	configureID := h2.send("media.configure", map[string]any{
		"scalePercent": 50,
		"maxFps":       5,
		"buffer": map[string]any{
			"bufferMinFps":    2,
			"maxBufferImages": 4,
			"maxBufferBytes":  1048576,
			"maxFrameAgeMs":   1500,
		},
	})
	configured, ok := h2.peer.waitResult(t, configureID).(map[string]any)
	if !ok {
		t.Fatalf("media.configure result is not an object")
	}
	if configured["state"] != "configured" {
		t.Fatalf("media.configure state = %v", configured["state"])
	}
	if applied, ok := configured["appliedToCapture"].(bool); !ok || applied {
		t.Fatalf("appliedToCapture = %v, want false (no active capture to apply to)", configured["appliedToCapture"])
	}
	effective, ok := configured["effective"].(map[string]any)
	if !ok {
		t.Fatalf("effective is not an object: %#v", configured["effective"])
	}
	if effective["scalePercent"] != 50 || effective["maxFps"] != 5 {
		t.Fatalf("effective values = %#v", effective)
	}
	if requested, ok := configured["requested"].(map[string]any); !ok || requested["scalePercent"] != 50 || requested["maxFps"] != 5 {
		t.Fatalf("requested values = %#v", configured["requested"])
	}
	if actual, ok := configured["actual"].(map[string]any); !ok || actual["scalePercent"] != 50 || actual["maxFps"] != 5 {
		t.Fatalf("actual values = %#v", configured["actual"])
	}
	bufferMap, ok := effective["buffer"].(map[string]any)
	if !ok || bufferMap["bufferMinFps"] != 2 || bufferMap["maxBufferImages"] != 4 {
		t.Fatalf("effective buffer = %#v", effective["buffer"])
	}
	limitations, ok := configured["limitations"].([]string)
	if !ok || len(limitations) == 0 || limitations[0] != "config_stored_for_next_media_start" {
		t.Fatalf("media.configure limitations = %#v", configured["limitations"])
	}

	conflictID := h2.send("media.configure", map[string]any{
		"maxFps": 5,
		"buffer": map[string]any{"bufferMinFps": 6},
	})
	conflictErr := h2.peer.waitError(t, conflictID)
	if conflictErr == nil || (conflictErr.OcuCode != "protocol/invalid_params" && conflictErr.OcuCode != "media/config_conflict") {
		t.Fatalf("conflict media.configure error = %#v", conflictErr)
	}
	unknownID := h2.send("media.configure", map[string]any{"unknown": 1})
	unknownErr := h2.peer.waitError(t, unknownID)
	if unknownErr == nil || unknownErr.OcuCode != "protocol/invalid_params" {
		t.Fatalf("unknown media.configure field error = %#v", unknownErr)
	}

	for _, params := range []map[string]any{
		{"kind": "latest"},
		{"kind": "lastN", "count": 2},
		{"kind": "since", "sinceFrameId": 10, "count": 2},
	} {
		pullID := h2.send("images.pull", params)
		pullResult, ok := h2.peer.waitResult(t, pullID).(map[string]any)
		if !ok {
			t.Fatalf("images.pull result is not an object")
		}
		if pullResult["state"] != "ok" {
			t.Fatalf("images.pull state = %v", pullResult["state"])
		}
		if count, ok := pullResult["count"].(int); !ok || count != 0 {
			t.Fatalf("images.pull count = %#v, want 0", pullResult["count"])
		}
		limits, ok := pullResult["limitations"].([]string)
		if !ok || len(limits) != 2 || limits[0] != "chunked_resource_not_wired" || limits[1] != "overlay_exclusion_unverified" {
			t.Fatalf("images.pull limitations = %#v", pullResult["limitations"])
		}
		if _, sweet := pullResult["images"]; sweet {
			// metadata key intentionally named manifest, not images
			t.Fatalf("unexpected images key")
		}
		if _, ok := pullResult["manifest"].([]any); !ok {
			t.Fatalf("images.pull manifest is not an array: %#v", pullResult["manifest"])
		}
		if _, ok := pullResult["chunks"].([]any); !ok {
			t.Fatalf("images.pull chunks is not an array: %#v", pullResult["chunks"])
		}
	}

	badPullID := h2.send("images.pull", map[string]any{"kind": "bogus"})
	badPullErr := h2.peer.waitError(t, badPullID)
	if badPullErr == nil || (badPullErr.OcuCode != "protocol/invalid_params" && badPullErr.OcuCode != "media/invalid_pull_request") {
		t.Fatalf("invalid images.pull error = %#v", badPullErr)
	}
}

func TestRuntimeCapabilitiesCLI(t *testing.T) {
	var out bytes.Buffer
	if err := Run([]string{"capabilities"}, &out, "test-version"); err != nil {
		t.Fatalf("runtime capabilities failed: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("runtime capabilities output is not JSON: %v\n%s", err, out.String())
	}
	if report["protocolVersion"] != ProtocolVersion || report["profile"] != Profile {
		t.Fatalf("runtime capabilities header = %#v", report)
	}
	versions, ok := report["availableSpecVersions"].([]any)
	if !ok || len(versions) != 2 || versions[0] != rtproto.SpecVersionV1 || versions[1] != rtproto.SpecVersionV2 {
		t.Fatalf("availableSpecVersions = %#v", report["availableSpecVersions"])
	}
	ext, ok := report["extensions"].(map[string]any)
	if !ok || ext["specVersion"] != rtproto.SpecVersionV2 {
		t.Fatalf("runtime capabilities extensions = %#v", report["extensions"])
	}
	cliCaps, ok := report["capabilities"].(map[string]any)
	if !ok || cliCaps["specVersion"] != ProtocolVersion {
		t.Fatalf("runtime capabilities base = %#v", report["capabilities"])
	}

	var extra bytes.Buffer
	err := Run([]string{"capabilities", "extra"}, &extra, "test-version")
	if err == nil {
		t.Fatalf("runtime capabilities accepted extra argument")
	}
}
