# Windows packaging, installer, and supply-chain foundation (MD-6)

Status: **static foundation only (unsigned / degraded)**. This directory and
`scripts/supply-chain/` define reproducible SBOM/provenance generation, an MSIX packaging
layout for x64 and arm64, and static CI validation for the Windows realtime MVP. No
code-signing certificate, no MSIX package, and no installer artifact is stored in this
repository. Real packaging, signing, install, upgrade, uninstall, and desktop E2E were **not**
executed for this change; every validation listed below is static.

## Layout

```
packaging/windows/
  AppxManifest.xml        MSIX manifest (full-trust Win32 entry + CLI execution alias)
  package-layout.json     Machine-readable install layout, entry points, signing contract
  Assets/                 Placeholder MSIX logo PNGs (brand color, replace before release)
  README.md               This document
scripts/supply-chain/
  lib.mjs                 Shared stdlib-only parsing/hashing helpers
  generate-sbom.mjs       Deterministic offline SBOM generator (CycloneDX-1.5-shaped JSON)
  generate-provenance.mjs Offline provenance manifest generator (commit + artifact hashes)
  build-msix.ps1          MSIX staging/pack/sign script (static validation via -ValidateOnly)
  Test-SupplyChainStatic.ps1  Static parser/XML/JSON/workflow/README checks
  supply-chain.test.mjs   Pure Node tests with temporary fixture repositories
```

Every architecture uses the existing `dist/windows/<arch>/` artifact directory:

| Path | Role |
| --- | --- |
| `dist/windows/amd64/open-computer-use.exe` | Go runtime (legacy CLI + `runtime serve/status/stop`) |
| `dist/windows/amd64/ocu-native-helper.exe` | Native C++ helper, side-by-side with the runtime |
| `dist/windows/arm64/...` | Same two binaries, arm64 layout (scripts support it; CI builds amd64 only) |

MSIX staging adds `AppxManifest.xml`, `Assets/*.png`, and the Electron reference host
application files under `electron\host\` (`clients/electron` sources/package manifests,
excluding `node_modules`). **The Electron runtime binary is not bundled by this foundation.**
The staged host files are listed honestly as reference-host sources; launching Electron
requires a separately packaged Electron runtime. A real release should replace this staging
step with a pinned Electron distribution step and sign the result with the same certificate.

Per-user install root (MSIX package root or `%LOCALAPPDATA%\Programs\OpenComputerUse` for a
future per-user MSI): `open-computer-use.exe`, `ocu-native-helper.exe`, `electron\host\...`.
User data stays in `%LOCALAPPDATA%\OpenComputerUse` (`endpoint.json` is ephemeral;
`protected-targets.json` is user configuration). No Windows service, no HKLM writes, no
scheduled task, and no default autostart are registered by this definition.

## Entry points and legacy CLI

The single MSIX `Application` is a full-trust Win32 entry (`Windows.FullTrustApplication`)
for `open-computer-use.exe` with `runFullTrust` capability. The manifest declares the
`open-computer-use.exe` app execution alias. Execution aliases forward arguments unchanged,
so the legacy CLI surface is preserved without wrappers:

- `open-computer-use.exe mcp` (legacy stdio MCP server; unchanged default behavior)
- `open-computer-use.exe call ...` / `snapshot` / `list-apps` / `doctor` / `capabilities`
- `open-computer-use.exe runtime serve`
- `open-computer-use.exe runtime status`
- `open-computer-use.exe runtime stop`

`package-layout.json` records these entry points as data so static tests can check the
manifest/layout consistency. The native helper is launched side-by-side by the runtime; it
is not a separate Start menu entry point.

## MSIX packaging and signing

`build-msix.ps1` reads `package-layout.json` and `AppxManifest.xml`, rewrites `Identity`
(`Version` from `plugin.json`, `ProcessorArchitecture` from `amd64 -> x64` / `arm64 -> arm64`,
`Publisher` from `-Publisher` or the signing certificate subject), verifies required artifacts
and logo assets, stages the layout into `dist/msix/<arch>/stage`, then calls `makeappx.exe`
and `signtool.exe` from `PATH` or the Windows Kits installation.

```powershell
# Static validation only: no staging, no makeappx, no signtool.
pwsh -NoProfile -File scripts/supply-chain/build-msix.ps1 -Arch amd64 -DistDir dist/windows/amd64 -ValidateOnly

# Signed package (requires a code-signing certificate; none is stored in the repo).
$env:OCU_MSIX_CERT_PASSWORD = '<pfx password from your secret store>'
pwsh -NoProfile -File scripts/supply-chain/build-msix.ps1 -Arch amd64 -CertPath C:\path\to\cert.pfx
# or use a certificate already in Cert:\CurrentUser\My:
pwsh -NoProfile -File scripts/supply-chain/build-msix.ps1 -Arch amd64 -CertThumbprint <40-hex-sha1>

# Explicitly unsigned development package (degraded; inspection only).
pwsh -NoProfile -File scripts/supply-chain/build-msix.ps1 -Arch amd64 -Unsigned
```

Signing contract and limitations:

- **Unsigned by default is refused.** Without `-CertThumbprint`/`-CertPath`, the script fails;
  `-Unsigned` must be passed explicitly and emits a warning. Unsigned MSIX output is a
  degraded development artifact: it is not installable on a normal machine without developer
  mode/sideloading and a trusted certificate, and it will trigger SmartScreen warnings.
- A signed package requires a certificate whose subject matches `Identity/@Publisher`
  (the script sets `Publisher` from the certificate subject when `-Publisher` is omitted and
  refuses a mismatch). The checked-in `CN=OpenComputerUse-UNSIGNED` publisher is a placeholder
  only.
- PFX passwords are read only from the environment variable named by `-CertPasswordEnvVar`
  (default `OCU_MSIX_CERT_PASSWORD`); passwords, tokens, and private keys are never written
  to the repository or printed (the logged `signtool` command redacts `/p`).
- `-TimestampUrl <url>` optionally adds an RFC 3161 timestamp; it is off by default so the
  script needs no network access unless the operator opts in.
- MakeAppx/Signtool availability is reported by `-ValidateOnly`; the tools are not vendored
  and no download is attempted.

## Install, upgrade, and uninstall semantics

These semantics are documented in `package-layout.json` and the script but **not executed** in
this static-only goal:

- **Install (per-user, no admin):** `Add-AppxPackage .\OpenComputerUse-<version>-amd64.msix`
  in the user's session. No admin elevation, service, HKLM registry write, or autostart.
- **Upgrade:** a new MSIX must keep the same `Identity/@Name` (`iFurySt.OpenComputerUse`) and
  signing certificate subject, and use a strictly higher four-part `Version`
  (`plugin.json` -> `MAJOR.MINOR.PATCH.0`). `open-computer-use.exe` and
  `ocu-native-helper.exe` always ship and update together in one package; never replace only
  one binary. Existing user data under `%LOCALAPPDATA%\OpenComputerUse` is left untouched.
- **Uninstall:** `Get-AppxPackage iFurySt.OpenComputerUse | Remove-AppxPackage` removes the
  package files only. User data (`protected-targets.json`, notes/config) is **preserved**, not
  silently deleted; the user can remove `%LOCALAPPDATA%\OpenComputerUse` manually.
- **Rollback:** install a higher-versioned rebuild or remove and reinstall a lower-version
  package after uninstalling; because both binaries share one package, version skew between
  runtime and helper cannot be introduced by the package manager.
- **Alternatives:** a WiX per-user MSI or NSIS script is not included yet. The roadmap
  (`docs/design-docs/skydive-realtime/10-delivery-testing-roadmap.md`) prefers per-user
  installation without admin; the MSIX definition follows that boundary. A future MSI would
  need its own upgrade/uninstall validation on a real machine.

## SBOM and provenance

Both generators use only the Node.js standard library, never touch the network, and emit
relative artifact paths with no machine-specific absolute paths. Both are deterministic: no
timestamp is written unless `--timestamp <iso|now>` is passed, so repeated runs over the
same inputs produce byte-identical output.

```powershell
node scripts/supply-chain/generate-sbom.mjs --arch amd64 --dist-dir dist/windows/amd64 --out dist/supply-chain/open-computer-use-sbom-amd64.json
node scripts/supply-chain/generate-provenance.mjs --arch amd64 --dist-dir dist/windows/amd64 --sbom dist/supply-chain/open-computer-use-sbom-amd64.json --timestamp now --out dist/supply-chain/open-computer-use-provenance-amd64.json
```

- **SBOM** (`bomFormat: CycloneDX`, `specVersion: 1.5` subset): built artifacts with size and
  SHA-256, Go module requirements and `go.sum` h1 checksums from
  `apps/OpenComputerUseWindows/go.mod`/`go.sum`, the Electron reference host closure from
  `clients/electron/package-lock.json` (including pinned Electron `45.7.0`), and native helper
  version/API/protocol metadata from `src/version.h`. `metadata.properties` includes
  `ocu:layoutComplete` and `ocu:missingArtifacts` so an incomplete `dist/` layout is reported
  rather than hidden.
- **Provenance**: source commit (from `--source-commit` or static `.git` metadata reading, no
  `git` invocation required), product/helper/Electron/Go toolchain versions, artifact
  SHA-256/sizes, layout completeness, and optional SBOM filename + SHA-256. It contains no
  secrets and never copies environment variables except an explicit timestamp argument.
- Limitations: these are unsigned local manifests, not GitHub artifact attestations and not a
  full license audit. `pkg:golang`/`pkg:npm` purls are informational. CI passes
  `--timestamp now` for the provenance manifest while keeping the SBOM timestamp-free for
  deterministic diffing.

## Static CI workflow

`.github/workflows/windows-static-supply-chain.yml` runs on `windows-2025` without any
desktop, helper execution, Electron launch, installer, or E2E interaction. It:

1. runs `Test-SupplyChainStatic.ps1` (PowerShell parser, XML/JSON, workflow, README checks);
2. runs the Node realtime/CLI baseline tests (`scripts/node-repl/*.test.mjs`);
3. runs the supply-chain pure Node tests (`scripts/supply-chain/*.test.mjs`);
4. runs `go vet ./...` and selected pure Go package tests;
5. compiles `open-computer-use.exe` (`go build -trimpath`) and `ocu-native-helper.exe` (MSVC);
6. generates the SBOM and provenance manifests over the compiled artifacts;
7. runs `build-msix.ps1 -ValidateOnly` (no staging, packaging, or signing);
8. uploads the compiled executables and manifests as workflow artifacts.

A self-hosted interactive E2E workflow is intentionally omitted here; real desktop E2E remains
manual (`scripts/tests/skydive/README.md`).

## Static validation commands

```powershell
pwsh -NoProfile -File scripts/supply-chain/Test-SupplyChainStatic.ps1
node --test scripts/supply-chain/*.test.mjs
node --check scripts/supply-chain/lib.mjs
node --check scripts/supply-chain/generate-sbom.mjs
node --check scripts/supply-chain/generate-provenance.mjs
node --test scripts/node-repl/*.test.mjs
pwsh -NoProfile -File scripts/supply-chain/build-msix.ps1 -Arch amd64 -ValidateOnly
```

## Known limitations

- No code-signing certificate or private key exists in the repository; signed packaging and
  SmartScreen reputation are unverified.
- `makeappx.exe`/`signtool.exe` packaging and signing were not executed in this static goal.
- Real MSIX install, upgrade, rollback, uninstall, and data-preservation behavior were not
  executed on a real desktop.
- MSIX logo PNGs under `Assets/` are generated solid-color placeholders, not final branding.
- The Electron reference host is staged as sources only; its runtime binary and packaging are
  not bundled, and no separate Start menu entry is declared for it in `AppxManifest.xml`.
- arm64 layout support is defined and validated statically by the scripts, but CI compiles
  amd64 only (no arm64 MSVC toolchain on the standard hosted runner).
- No WiX MSI/NSIS installer script, no GitHub artifact attestation (`actions/attest-*`), and no
  interactive E2E job are included in this change.
