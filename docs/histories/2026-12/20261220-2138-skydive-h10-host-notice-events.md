# Skydive H-10 host direct notice events

Date: 2026-12-20

## Background

The queue-mode real-model E2E (`real-model-overlay-reply.mjs --turn-policy queue`) previously had to infer queueing from timing because the Go controller host never printed backend turn notices. This slice exposes allowlisted notice events from `cmd/skydive-agent-host` and makes the overlay-reply E2E record direct notice evidence, while keeping timing inference as a fallback for older hosts.

## Changes

### Go host (`apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`)

- `statusNoticeName` maps `agentbackend.TurnNotice` to a fixed allowlisted snake_case label: `new_input_interrupt`, `new_input_queued`, `queued_input_started`, `cancelled`, `closed`, unknown values map to `unknown`; `NoticeNone` maps to empty and is ignored. No backend-provided or snapshot text is ever logged.
- `logStatusNotice` reads the notice from the status event (falling back to `Snapshot.Notice`), dedupes against the last observed notice, and emits `EVENT notice=<name>`.
- `emit` is now mutex-guarded (`emitMu`) and writes to an injectable `emitWriter` (default `os.Stdout`).

### Go tests (`main_test.go`)

- `TestStatusNoticeNameCoversKnownNoticesAllowlisted`: verifies the allowlist mapping, including an arbitrary/secret notice string mapping to `unknown` and empty notice being ignored.
- `TestQueuePolicyLogsNoticeEventsWithoutSensitiveText`: queue policy emits `EVENT notice=new_input_queued` and `EVENT notice=queued_input_started`, and host event output does not leak task text, reply text, page content or unknown notice text.

### E2E script (`scripts/tests/skydive/real-model-overlay-reply.mjs`)

- Queue mode records direct evidence: `queuedNoticeObserved` (`EVENT notice=new_input_queued`), `queuedInputStartedObserved` (`EVENT notice=queued_input_started`), and `queueDirectEvidence` (both observed).
- `queueCase`: `queued_direct_evidence` when both notice lines are captured, `queued_partial_notice_evidence` when only one is captured; otherwise the existing timing fallback (`queued_inferred_from_timing` / `reply_after_turn_end`) is retained.
- `queuedNoticeObserved`/`queuedInputStartedObserved` checks are only added to the check list when at least one notice is present, so older host builds keep their previous behavior.

## Verification (static only this turn)

```text
gofmt (host files)                                    -> clean
go vet ./cmd/skydive-agent-host                       -> exit 0
go test ./cmd/skydive-agent-host -count=1             -> ok 0.099s
node --check scripts/tests/skydive/real-model-overlay-reply.mjs -> exit 0
git diff --check                                      -> exit 0 (docs lane)
```

No real-model rerun was performed this turn. The existing evidence `real-overlay-reply-2026-12-20T09-52-55-258Z` predates the notice output (it recorded `queueCase=queued_inferred_from_timing` and `queuedInputStartedObserved=false`); a real-model queue run with a valid key is still pending and should now report `queueCase=queued_direct_evidence` once both notice lines are captured. Do not claim that rerun passed yet.

## Remaining limits

- Real-model queue E2E with direct-notice checks is still pending (existing evidence predates host notice output).
- Timing fallback (`queued_inferred_from_timing`) remains for older hosts or runs where notice lines are not captured.
- Only fixed allowlisted notice labels are emitted; unknown values collapse to `unknown`, and no notice payload/text is logged.
- Default turn policy remains `interrupt`.

## Files affected

- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main.go`
- `apps/OpenComputerUseWindows/cmd/skydive-agent-host/main_test.go`
- `scripts/tests/skydive/real-model-overlay-reply.mjs`
- Docs: `docs/design-docs/skydive-realtime/{20-overlay-communication-requirements,14-requirements-priorities}.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`, `scripts/tests/skydive/README.md`, this history
