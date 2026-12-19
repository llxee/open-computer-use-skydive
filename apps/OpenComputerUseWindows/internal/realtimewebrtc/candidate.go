package realtimewebrtc

import (
	"net"
	"strings"

	"github.com/pion/webrtc/v4"
)

// denyAllCandidates is the conservative default while S1 has not frozen the
// local ICE candidate policy. It is intentionally not a final allowlist.
func denyAllCandidates(net.IP) bool {
	return false
}

// newSettingEngine wires the candidate filter hook into Pion for both local
// candidate gathering and remote candidate acceptance.
//
// Pending S1, the default filter denies everything so the returned answer SDP
// does not silently advertise local host candidates. Callers conducting S1
// experiments may supply an explicit CandidateFilter; that filter is still
// the only authority on which addresses are permitted.
func newSettingEngine(filter func(net.IP) bool) webrtc.SettingEngine {
	var settingEngine webrtc.SettingEngine
	if filter == nil {
		settingEngine.SetIPFilter(denyAllCandidates)
		settingEngine.SetRemoteIPFilter(denyAllCandidates)
		return settingEngine
	}
	settingEngine.SetIPFilter(filter)
	settingEngine.SetRemoteIPFilter(filter)
	// Pion excludes loopback candidates by default even when an IP filter
	// allows them. Enable loopback only when the caller has supplied an
	// explicit filter; the filter still decides whether loopback is published.
	settingEngine.SetIncludeLoopbackCandidate(true)
	return settingEngine
}

// remoteCandidateAllowed reports whether a remote candidate should be passed
// to Pion. Empty candidate strings (end-of-candidates) are allowed through.
// Non-IP addresses (for example mDNS hostnames) are denied unless S1 defines
// an explicit policy; this prevents hidden resolution attempts pending S1.
func remoteCandidateAllowed(candidate string, filter func(net.IP) bool) bool {
	if strings.TrimSpace(candidate) == "" {
		return true
	}
	if filter == nil {
		return false
	}
	address := candidateAddress(candidate)
	if address == "" {
		return false
	}
	ip := net.ParseIP(address)
	if ip == nil {
		return false
	}
	return filter(ip)
}

// candidateAddress extracts the address field from an ICE candidate string in
// the form "[a=]candidate:<foundation> <component> <protocol> <priority>
// <address> <port> typ <type> ...".
func candidateAddress(candidate string) string {
	value := strings.TrimSpace(candidate)
	value = strings.TrimPrefix(value, "a=")
	value = strings.TrimPrefix(value, "candidate:")
	fields := strings.Fields(value)
	if len(fields) < 6 {
		return ""
	}
	return fields[4]
}
