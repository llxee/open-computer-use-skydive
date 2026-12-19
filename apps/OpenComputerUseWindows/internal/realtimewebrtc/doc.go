// Package realtimewebrtc is the M0 Pion transport adapter for the Skydive
// realtime MVP (docs/design-docs/skydive-realtime/12-mvp.md milestone M0).
//
// The adapter owns at most one PeerConnection at a time. It accepts one remote
// offer SDP, negotiates one H264 video m-line (answer sendonly for a client
// recvonly offer) and one ordered/reliable ocu.control DataChannel opened by
// the remote peer, then returns the answer SDP, a connectionId and an
// expiresAt timestamp.
//
// Scope and honesty boundaries:
//   - No STUN or TURN servers are configured (ICEServers is empty).
//   - No WGC capture, native helper, encoder, RTP media generation or real
//     media pipeline is implemented. The H264 track is a clearly fake,
//     negotiation-only placeholder; no RTP packets are written to it.
//   - No protocol JSON-RPC methods are implemented here; the runtime pipe lane
//     owns signaling/protocol wiring.
//   - ICE candidate policy is explicitly unresolved pending S1 evidence. The
//     default (Config.CandidateFilter == nil) denies every local candidate
//     gathered into the answer and every remote candidate passed to
//     AddICECandidate, so the answer does not silently publish a broad host
//     candidate set. S1 must freeze the allowed local candidate set and
//     provide packet-capture evidence; this package makes no claim that any
//     candidate set is accepted or that external traffic is impossible.
package realtimewebrtc
