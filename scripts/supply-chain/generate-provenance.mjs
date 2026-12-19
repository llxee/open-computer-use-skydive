#!/usr/bin/env node
// Offline build provenance manifest generator for Windows realtime MVP artifacts.
// Reads repository metadata and already-built files statically. Never reads environment
// secrets, never calls the network, and never emits absolute machine paths.

import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import {
  TOOL_VERSION,
  assertNoMachinePathsInOutput,
  layoutStatus,
  listArtifacts,
  parseCliArgs,
  readRepoMetadata,
  resolveSourceMetadata,
  resolveTimestamp,
  scriptRepoRoot,
  sha256Hex,
  writeOutputFile,
  EXPECTED_ARTIFACTS,
} from "./lib.mjs";

const HELP = `Usage: node scripts/supply-chain/generate-provenance.mjs [options]

Options:
  --repo <dir>            Repository root (default: derived from script location)
  --dist-dir <dir>        Artifact directory (default: <repo>/dist/windows/amd64)
  --arch <name>           Target architecture label (default: basename of --dist-dir)
  --source-commit <sha>   40-hex source commit (default: read statically from .git)
  --dirty                 Explicitly mark the working tree dirty/uncommitted
  --sbom <file>           Optional SBOM file to hash and reference (basename only in output)
  --timestamp <iso|now>   Optional ISO-8601 timestamp; omitted by default for determinism
  --out <file>            Write JSON to a file instead of stdout
  -h, --help              Show help

The manifest contains source commit, artifact SHA-256/sizes, product and toolchain versions
from repository files, and optional SBOM linkage. It contains no secrets or machine paths.
`;

function buildProvenance({ repoRoot, distDir, arch, source, timestamp, sbomPath }) {
  const meta = readRepoMetadata(repoRoot);
  const artifacts = listArtifacts(distDir);
  const layout = layoutStatus(artifacts.map((artifact) => artifact.path));
  const repository = meta.plugin.repository ?? "https://github.com/iFurySt/open-computer-use";
  const buildOs = process.platform;

  const provenance = {
    schemaVersion: "1.0",
    subject: {
      name: meta.plugin.name,
      version: meta.plugin.version,
      repository,
    },
    source: {
      commit: source.commit,
      commitSource: source.commitSource,
      dirty: source.dirty,
      dirtyNote: source.dirtyNote,
    },
    staticOnly: true,
    signing: {
      signed: false,
      status: "unsigned-static-only",
      note: "Static CI compiles artifacts without code signing; MSIX signing is a separate release step.",
    },
    build: {
      os: buildOs,
      arch,
      goToolchain: meta.go.toolchain,
      goModule: meta.go.module.module,
      goModuleDirective: meta.go.module.goVersion,
      helperVersion: meta.helper.version,
      helperApiVersion: meta.helper.apiVersion ?? "unknown",
      helperProtocolVersion: meta.helper.protocolVersion ?? "unknown",
      electronHost: {
        name: meta.electron.name,
        version: meta.electron.version,
        electron: meta.electron.pinnedElectron ?? "unknown",
      },
      generator: {
        name: "ocu-provenance-generator",
        version: TOOL_VERSION,
        path: "scripts/supply-chain/generate-provenance.mjs",
      },
      sbomGenerator: "scripts/supply-chain/generate-sbom.mjs",
      expectedArtifacts: EXPECTED_ARTIFACTS.map((entry) => entry.path),
    },
    layoutComplete: layout.complete,
    missingArtifacts: layout.missing,
    artifacts: artifacts.map((artifact) => ({
      path: artifact.path,
      role: artifact.role,
      sizeBytes: artifact.sizeBytes,
      sha256: artifact.sha256,
    })),
  };

  if (sbomPath) {
    if (!existsSync(sbomPath)) {
      throw new Error(`SBOM file not found: ${sbomPath}`);
    }
    const sbomBytes = readFileSync(sbomPath);
    provenance.sbom = {
      file: path.basename(sbomPath),
      sizeBytes: sbomBytes.length,
      sha256: sha256Hex(sbomBytes),
    };
  }

  if (timestamp) {
    provenance.timestamp = timestamp;
  }
  return provenance;
}

function main() {
  const { options } = parseCliArgs(process.argv.slice(2), {
    valueOptions: ["repo", "dist-dir", "arch", "source-commit", "sbom", "timestamp", "out"],
    booleanOptions: ["dirty"],
  });
  if (options.help) {
    process.stdout.write(HELP);
    return;
  }
  const repoRoot = options.repo
    ? path.resolve(process.cwd(), options.repo)
    : scriptRepoRoot(import.meta.url);
  const distDir = options["dist-dir"]
    ? path.resolve(process.cwd(), options["dist-dir"])
    : path.join(repoRoot, "dist", "windows", "amd64");
  const arch = options.arch ?? path.basename(distDir);
  if (!/^[a-z0-9]+$/.test(arch)) {
    throw new Error(`Unsupported --arch value: ${arch}`);
  }
  const source = resolveSourceMetadata(repoRoot, options["source-commit"], {
    dirty: options.dirty === true,
  });
  const timestamp = resolveTimestamp(options.timestamp);
  const sbomPath = options.sbom ? path.resolve(process.cwd(), options.sbom) : null;
  const provenance = buildProvenance({
    repoRoot,
    distDir,
    arch,
    source,
    timestamp,
    sbomPath,
  });
  const text = `${JSON.stringify(provenance, null, 2)}\n`;
  assertNoMachinePathsInOutput(text, [repoRoot, distDir, process.cwd(), sbomPath]);
  if (options.out) {
    const outPath = path.resolve(process.cwd(), options.out);
    writeOutputFile(outPath, text);
    process.stderr.write(
      `[generate-provenance] wrote ${path.basename(outPath)} (${provenance.artifacts.length} artifacts, commit ${provenance.source.commit}${provenance.source.dirty ? ", dirty" : ""})\n`,
    );
  } else {
    process.stdout.write(text);
  }
}

try {
  main();
} catch (error) {
  process.stderr.write(`generate-provenance: ${error.message}\n`);
  process.exitCode = 1;
}
