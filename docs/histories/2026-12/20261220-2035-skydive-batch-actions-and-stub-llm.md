# Skydive batch actions (`perform_actions`) and deterministic stub LLM backend

Date: 2026-12-20

## Background

The batched input requirements (`16-batched-input-requirements.md`) asked for one provider step / one tool call to run an ordered sequence of existing computer-use actions (for example click an input, type text, click submit) instead of paying one model round trip per action. Two pieces were needed: the runtime/provider capability itself, and a deterministic way to verify the full host → runtime → Electron → WPF fixture path without a real model or credential. This batch delivered both, plus the docs updates recording what is actually verified and what remains open.

## Changes

### Go runtime capability (`internal/rtproto`)

- `extensions.agent.batchActions` (`internal/rtproto/version.go`): status `available`, transport `sequential_actions_append`, `maxBatchSteps: 8`, `maxBatchTextBytes: 16384`, `maxBatchWaitMs: 60000`, `maxBatchTimeoutMs: 120000`, `timeoutScope: "step_boundaries"`, `sharedSnapshotRequired: true`, `failFast: true`, `perStepConsent: true`, `partialNoRollback: true`.
- `internal/rtproto/rtproto_test.go` asserts these values; `gofmt`, `go vet`, and tests pass.
- `runtime.ps1` was not changed: the runtime still executes sequential `actions.append` / `actions.finish` calls; the batch is a provider/adapter-level orchestration, not a new runtime RPC.

### Provider/backend (`internal/agentbackend`, `internal/agentopenai`)

- New `perform_actions` tool with a closed schema (`actions` array of 1..8 entries reusing the existing single-action schema).
- `ProviderTurn.Actions`; `ContextBatchResult` / `ContextItem.BatchResult` with `BatchResult{Status completed|partial|failed, Total, Delivered, StoppedAt, ErrorCode, ErrorMessage, Steps[]BatchStepResult{Index, ActionID, Type, Status, Delivery, ErrorCode, ErrorMessage}}`; `ActionMetrics.BatchIndex` / `BatchSize`; provider step kind `batch_actions`; constants `MaxBatchSteps=8`, `MaxBatchTextBytes=16384`, `MaxBatchWaitMs=60000`, `MaxBatchTimeoutMs=120000`.
- `executeTurn` validates the whole batch before any side effect: 1..8 steps, `validateAction` per step, all non-wait steps share a non-empty `target.snapshotId`, batch text/value byte budget, wait `durationMs` sum budget, within-batch and cross-decision loop guard. It then assigns IDs `turn-%d-step-%d-%d` and runs each step through the existing `submitAndResolveAction`, so per-step validation, protected-target consent, cancel, and unknown-no-retry behavior are unchanged.
- The first non-delivered step stops the batch; remaining steps stay `not_started`. One aggregate `batch_result` context item is emitted; there is no per-step observation refresh. Malformed `perform_actions` arguments become a `ToolError` so the model can retry. The system prompt documents the tool and rule 15.
- Tests: `internal/agentbackend/batch_test.go` covers sequential execution/IDs/context/metrics, fail-fast partial, first-step failure, 7 pre-execution rejections, consent-denied protected step, wall-clock timeout at a step boundary, and both loop guards. `internal/agentopenai/batch_test.go` covers the schema, valid parsing (including wait-only), 15 malformed cases, parse error → `ToolError`, and `batch_result` rendering.

### Stub LLM backend and deterministic E2E

- New `scripts/tests/skydive/lib/stub-llm-backend.mjs`: reusable scriptable OpenAI-compatible SSE `/v1/chat/completions` stub. Exports `createStubLlmBackend({script, recordFile, defaultFinalAnswer='STUB_DONE', model})`; steps are a fixed script array/function/promise (`{tool:'perform_actions', arguments:{...}}`, `{tool:'finish', ...}`, etc.); unscripted requests finish with the default. Recorded requests are sanitized (Authorization scheme only, image data URLs omitted, texts truncated); a function script responder receives the full user text.
- Unit tests `scripts/node-repl/stub-llm-backend.test.mjs`: 2 pass.
- New `scripts/tests/skydive/stub-batch-actions.mjs`: deterministic E2E with no API key (a dummy env value is used and never logged). It starts runtime + WPF fixture (`-HoldForeground`, fixture geometry `fixtureX/Y 100`, `520x360` so `editTarget` is not clipped; the default `420x220` fixture now clips `editTarget` after hover/drag controls were added) + UI-only Electron + consent dialog driver + host built from the current Go tree pointed at `--api-endpoint <stub>/v1`. The stub responder parses the latest observation `snapshotId`/`automationIds` and returns one `perform_actions` batch: click `editTarget` → `type_text` `editTarget` `"OCU batch stub OK"` → click `recordEditButton`; the second request parses `batch_result` and finishes `BATCH_STUB_DONE`.
- The first two E2E runs failed because the fixture geometry clipped `editTarget` (test geometry issue, fixed in the test), not a product bug.

## Tests and evidence

- Go: `gofmt`/`go vet` clean; `rtproto`, `agentbackend`, `agentopenai` tests pass (including the new batch tests).
- Node: `node --test scripts/node-repl/stub-llm-backend.test.mjs` → 2 pass.
- E2E evidence: `<TEMP>\opencode\skydive-test\stub-batch-actions-run3` (outside the repo, not committed): `passed=true`, `failedChecks=[]`, 18/18 checks true (`hostExitZero`, `hostResultOk`, `stateDone`, `finalAnswerExpected`, `providerStepsTwo`, `turnsCompletedOne`, `turnsStartedOne`, `stubRequestCountTwo`, `stubExposesBatchTool`, `stubFirstRequestRequestedBatch`, `stubSecondRequestFinished`, `batchResultCompleted`, `fixtureRecordClicked`, `fixtureEditTextMatches`, `fixtureVerifyNotClicked`, `consentDriverZero`, `stubClosed`, `cleanupOk`).
- Usage/metrics in that run: `providerSteps=2`, `turnsCompleted=1`, `turnsStarted=1`, `actionsSubmitted=3`, turn `13571.859 ms`, 2 observations (`3994.474 ms`), 2 image requests, 3 delivered actions with submit times ~3.21 s / 2.64 s / 3.53 s (`actionTotalMs=9371.835`); first provider step kind `batch_actions`, second `finish`; fixture `editText="OCU batch stub OK"`, `recordClicks=1`, `verifyClicks=0`; cleanup removed endpoint/config and left no helper or new processes.

## Limits

- The batch does not auto-refresh the observation between steps; steps that need an intermediate observation must be separate provider calls.
- No rollback: later failure can leave earlier delivered side effects (`partialNoRollback: true`); the result reports `partial` with per-step status.
- Timeouts are checked at step boundaries (`timeoutScope: step_boundaries`), not mid-step.
- Real-model batch E2E has not been run yet; verification so far is the deterministic stub E2E plus Go/Node unit tests.
- `runtime.ps1` is untouched (still single-action execution via sequential `actions.append`/`actions.finish`).
- TTFT/headers/firstContent semantics are unchanged: they are still measured per provider request.

## Files affected

- `apps/OpenComputerUseWindows/internal/rtproto/version.go`
- `apps/OpenComputerUseWindows/internal/rtproto/rtproto_test.go`
- `apps/OpenComputerUseWindows/internal/agentbackend/{backend.go,backend_test.go,metrics.go,provider.go,batch_test.go}`
- `apps/OpenComputerUseWindows/internal/agentopenai/{provider.go,provider_test.go,overlay_test.go,batch_test.go}`
- `scripts/tests/skydive/lib/stub-llm-backend.mjs` (new)
- `scripts/node-repl/stub-llm-backend.test.mjs` (new)
- `scripts/tests/skydive/stub-batch-actions.mjs` (new)
- Docs: `docs/design-docs/skydive-realtime/{16-batched-input-requirements,14-requirements-priorities,README}.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`, `docs/ARCHITECTURE.md`, `scripts/tests/skydive/README.md`, this history
