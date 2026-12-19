// Package rtproto contains the pure-Go, contract-only scaffolding for the
// Skydive realtime protocol v0.2 extension.
//
// The package is deliberately transport-free, OS-free and side-effect free:
// it defines version negotiation, additive v0.2 capability reporting, strict
// closed-schema decoding for media.configure, image pull and image chunk
// requests, and a deterministic chunked-resource transfer planner.
//
// The frozen v0.1 wire contract is unchanged. These helpers do not start
// capture, perform image transport, write to disk, or embed image bytes in
// control-plane JSON metadata.
package rtproto
