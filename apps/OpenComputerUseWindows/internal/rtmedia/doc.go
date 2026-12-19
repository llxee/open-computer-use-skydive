// Package rtmedia implements the pure-Go, cross-platform core domain for
// Skydive realtime cost control (MR-2) and image-first perception (MR-3).
//
// Scope:
//   - Sampling/cost configuration: scalePercent (10..100 step 5, default 100),
//     maxFps (1..30), bounded image-buffer configuration and conflict
//     validation with structured errors.
//   - Linear downsampling with deterministic round-half-to-even dimensions
//     (see ScaleDimensions).
//   - FrameLimiter: strict time-based decimation without bursts or backlog.
//   - JPEG/PNG encoding helpers with metadata (FrameMeta/EncodedImage).
//   - ImageBuffer: bounded in-memory visual frame buffer (count/bytes/age
//     eviction, no disk I/O, concurrency safe).
//   - TurnController: turn-gated explicit Pull delivery (latest/lastN/since)
//     and interrupt/queue user-input preemption policies.
//
// This package deliberately contains no OS-specific imports, no capture code,
// no network transport, no disk persistence and no protocol wiring. It is a
// domain library intended to be integrated later behind negotiated protocol
// capabilities; it does not change the frozen v0.1 protocol.
package rtmedia
