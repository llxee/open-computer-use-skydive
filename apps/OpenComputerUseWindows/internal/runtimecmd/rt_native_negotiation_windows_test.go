//go:build windows

package runtimecmd

import (
	"testing"

	"github.com/iFurySt/open-computer-use/apps/opencomputerusewindows/internal/rtproto"
)

func TestNativeInputRequiresExplicitV2Negotiation(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		flag          any
		want          bool
	}{
		{"legacy", "0.1", true, false}, {"ordinary", "0.2", nil, false}, {"invalid", "0.2", "true", false}, {"opt-in", "0.2", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRTTestHarness(t)
			params := initializeV2Params(tc.version)
			if tc.flag != nil {
				params["capabilities"].(map[string]any)["experimental"].(map[string]any)[rtproto.NativeInputProfile] = tc.flag
			}
			result := jsonMap(t, h.peer.waitResult(t, h.send("initialize", params)))
			accepted := result["capabilities"].(map[string]any)["experimental"].(map[string]any)[rtproto.NativeInputProfile] == true
			startV2Session(t, h)
			if accepted != tc.want || h.server.rt.nativeInput != tc.want {
				t.Fatal("incorrect native input negotiation")
			}
		})
	}
}
