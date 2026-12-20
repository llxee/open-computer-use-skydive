# Skydive H-6 interactive CI workflow extra steps

Date: 2026-12-20

## Background

The manual self-hosted interactive E2E workflow (`.github/workflows/windows-interactive-e2e.yml`) previously ran only `e2e.mjs`, `actions-text.mjs`, `protected-negative.mjs` (4 modes) and `real-model.mjs`. This slice adds bounded steps for existing real-device E2E scripts so the interactive CI covers desktop window discovery, modifier chords and overlay reply routing as well.

## Changes

`.github/workflows/windows-interactive-e2e.yml` now runs three additional steps between "Protected-target negative paths" and "Real-model E2E":

- **Desktop window discovery E2E**: `node scripts/tests/skydive/desktop-window.mjs --out "$env:SKYDIVE_E2E_ROOT/desktop-window"`
- **Modifier chord E2E**: `node scripts/tests/skydive/chord-action.mjs --out "$env:SKYDIVE_E2E_ROOT/chord-action"`
- **Overlay reply E2E**: `node scripts/tests/skydive/overlay-reply.mjs --out "$env:SKYDIVE_E2E_ROOT/overlay-reply"`

Each new step sets `timeout-minutes: 10` and keeps the `if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }` fail guard.

Not added:

- `desktop-open.mjs`: real desktop probe (takes over taskbar/Start/clock/hotkey surfaces); intentionally excluded from CI.
- `overlay-exclusion.mjs`: WGC frame-sampling/pixel-comparison E2E; intentionally excluded from CI.
- No step for `real-model-chunked.mjs` because that script does not exist.

The workflow now has 15 steps in 1 job.

## Verification (static only)

```text
node --check scripts/tests/skydive/desktop-window.mjs  -> exit 0
node --check scripts/tests/skydive/chord-action.mjs    -> exit 0
node --check scripts/tests/skydive/overlay-reply.mjs   -> exit 0
YAML parse (go.yaml.in/yaml/v3)                        -> 1 job, 15 steps, runs-on [self-hosted, windows, interactive-desktop]
line endings / tabs                                    -> LF, no tabs
git diff --check                                       -> exit 0 (docs lane)
```

The workflow has still never been executed on a real self-hosted `interactive-desktop` runner; this slice is static-only/unexecuted.

## Remaining limits

- Workflow has never run on GitHub/self-hosted interactive-desktop runner; all steps remain statically verified only.
- Still requires a dedicated unlocked interactive desktop runner with the VS/SDK toolchain and the `OCU_MODEL_API_KEY` secret.
- `desktop-open.mjs` and `overlay-exclusion.mjs` are intentionally not CI steps.

## Files affected

- `.github/workflows/windows-interactive-e2e.yml`
- Docs: `docs/design-docs/skydive-realtime/14-requirements-priorities.md`, `docs/exec-plans/active/20261220-medium-plus-implementation.md`, `scripts/tests/skydive/README.md`, this history
