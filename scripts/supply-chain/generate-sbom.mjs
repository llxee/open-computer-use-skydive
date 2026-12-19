#!/usr/bin/env node
// Deterministic, offline SBOM generator for Windows realtime MVP artifacts.
// Emits a CycloneDX-1.5-shaped JSON document (subset) from static repository files and
// already-built files under dist/windows/<arch>/. No network access, no absolute paths,
// and no timestamp by default so repeated runs over identical inputs are byte-identical.

import path from "node:path";
import {
  TOOL_VERSION,
  assertNoMachinePathsInOutput,
  buildNpmPurl,
  compareText,
  formatUuidFromHash,
  layoutStatus,
  listArtifacts,
  parseCliArgs,
  readRepoMetadata,
  resolveSourceMetadata,
  resolveTimestamp,
  scriptRepoRoot,
  sha256Hex,
  stableStringify,
  writeOutputFile,
  EXPECTED_ARTIFACTS,
} from "./lib.mjs";

const HELP = `Usage: node scripts/supply-chain/generate-sbom.mjs [options]

Options:
  --repo <dir>            Repository root (default: derived from script location)
  --dist-dir <dir>        Artifact directory (default: <repo>/dist/windows/amd64)
  --arch <name>           Target architecture label (default: basename of --dist-dir)
  --source-commit <sha>   40-hex source commit (default: read statically from .git)
  --dirty                 Explicitly mark the working tree dirty/uncommitted
  --timestamp <iso|now>   Optional ISO-8601 timestamp; omitted by default for determinism
  --out <file>            Write JSON to a file instead of stdout
  -h, --help              Show help

The SBOM lists:
  - built artifacts with size and SHA-256 (relative paths only)
  - Go module requirements/sums from apps/OpenComputerUseWindows/go.mod + go.sum
  - Electron host dependency manifest from clients/electron/package-lock.json
  - native helper version/API/protocol metadata from source version.h
`;

function buildSbom({ repoRoot, distDir, arch, source, timestamp }) {
  const meta = readRepoMetadata(repoRoot);
  const sourceCommit = source.commit;
  const artifacts = listArtifacts(distDir);
  const layout = layoutStatus(artifacts.map((artifact) => artifact.path));

  const productRef = `product:${meta.plugin.name}@${meta.plugin.version}`;
  const productComponent = {
    type: "application",
    "bom-ref": productRef,
    name: meta.plugin.name,
    version: meta.plugin.version,
    purl: `pkg:generic/${meta.plugin.name}@${meta.plugin.version}?os=windows&arch=${encodeURIComponent(arch)}`,
  };
  if (meta.plugin.license) {
    productComponent.licenses = [{ license: { id: meta.plugin.license } }];
  }

  const artifactComponents = artifacts.map((artifact) => ({
    type: "file",
    "bom-ref": `artifact:${artifact.path}`,
    name: artifact.path,
    version: meta.plugin.version,
    hashes: [{ alg: "SHA-256", content: artifact.sha256 }],
    properties: [
      { name: "ocu:artifact.role", value: artifact.role },
      { name: "ocu:artifact.sizeBytes", value: String(artifact.sizeBytes) },
      { name: "ocu:arch", value: arch },
    ],
  }));

  const helperComponent = {
    type: "application",
    "bom-ref": "component:ocu-native-helper",
    name: "ocu-native-helper",
    version: meta.helper.version,
    properties: [
      { name: "ocu:helper.apiVersion", value: meta.helper.apiVersion ?? "unknown" },
      { name: "ocu:helper.protocolVersion", value: meta.helper.protocolVersion ?? "unknown" },
    ],
  };

  const electronHostComponent = {
    type: "application",
    "bom-ref": `component:${meta.electron.name}`,
    name: meta.electron.name,
    version: meta.electron.version,
    properties: [
      { name: "ocu:electron.pinned", value: meta.electron.pinnedElectron ?? "unknown" },
    ],
  };

  // Go modules: every go.mod requirement plus go.sum-only entries (for example test-only
  // transitive modules that are verified by go.sum but not listed as direct requirements).
  const modRequires = new Map();
  for (const requirement of meta.go.module.requires) {
    modRequires.set(`${requirement.module}@${requirement.version}`, requirement);
  }
  const goEntries = [];
  for (const [key, requirement] of modRequires) {
    goEntries.push({
      key,
      module: requirement.module,
      version: requirement.version,
      listed: true,
      indirect: requirement.indirect,
      h1: meta.go.sum.get(key) ?? null,
    });
  }
  for (const [key, h1] of meta.go.sum) {
    if (modRequires.has(key)) continue;
    const split = key.lastIndexOf("@");
    goEntries.push({
      key,
      module: key.slice(0, split),
      version: key.slice(split + 1),
      listed: false,
      indirect: null,
      h1,
    });
  }
  goEntries.sort(
    (left, right) => compareText(left.module, right.module) || compareText(left.version, right.version),
  );

  const goComponents = goEntries.map((entry) => {
    const properties = [
      { name: "ocu:component.role", value: "go-module" },
      { name: "ocu:go.requireListed", value: entry.listed ? "true" : "false" },
    ];
    if (entry.listed) {
      properties.push({ name: "ocu:go.indirect", value: entry.indirect ? "true" : "false" });
    }
    if (entry.h1) {
      properties.push({ name: "ocu:go.sum.h1", value: entry.h1 });
    }
    return {
      type: "library",
      "bom-ref": `go:${entry.key}`,
      name: entry.module,
      version: entry.version,
      purl: `pkg:golang/${entry.module}@${entry.version}`,
      properties,
    };
  });

  // Electron host npm dependency closure (dev dependencies included; Electron is a devDependency).
  const npmComponents = meta.electron.packages.map((entry) => {
    const properties = [
      { name: "ocu:component.role", value: "npm-package" },
      { name: "ocu:npm.dev", value: entry.dev ? "true" : "false" },
      { name: "ocu:npm.path", value: entry.path },
    ];
    if (entry.optional) properties.push({ name: "ocu:npm.optional", value: "true" });
    if (entry.license) properties.push({ name: "ocu:npm.license", value: entry.license });
    if (entry.integrity) properties.push({ name: "ocu:npm.integrity", value: entry.integrity });
    if (entry.resolved) properties.push({ name: "ocu:npm.resolved", value: entry.resolved });
    return {
      type: "library",
      "bom-ref": `npm:${entry.path}@${entry.version}`,
      name: entry.name,
      version: entry.version,
      purl: buildNpmPurl(entry.name, entry.version),
      properties,
    };
  });

  const metadataProperties = [
    { name: "ocu:arch", value: arch },
    { name: "ocu:sourceCommit", value: sourceCommit },
    { name: "ocu:sourceCommitSource", value: source.commitSource },
    { name: "ocu:sourceDirty", value: source.dirty ? "true" : "false" },
    { name: "ocu:staticOnly", value: "true" },
    { name: "ocu:signed", value: "false" },
    { name: "ocu:signingStatus", value: "unsigned-static-only" },
    { name: "ocu:goToolchain", value: meta.go.toolchain },
    { name: "ocu:goModule", value: meta.go.module.module },
    { name: "ocu:goModuleDirective", value: meta.go.module.goVersion },
    { name: "ocu:helperVersion", value: meta.helper.version },
    { name: "ocu:helperApiVersion", value: meta.helper.apiVersion ?? "unknown" },
    { name: "ocu:helperProtocolVersion", value: meta.helper.protocolVersion ?? "unknown" },
    { name: "ocu:electronHost", value: `${meta.electron.name}@${meta.electron.version}` },
    { name: "ocu:electronPinned", value: meta.electron.pinnedElectron ?? "unknown" },
    { name: "ocu:artifactCount", value: String(artifacts.length) },
    { name: "ocu:layoutComplete", value: layout.complete ? "true" : "false" },
    { name: "ocu:expectedArtifacts", value: EXPECTED_ARTIFACTS.map((entry) => entry.path).join(",") },
  ];
  if (layout.missing.length > 0) {
    metadataProperties.push({ name: "ocu:missingArtifacts", value: layout.missing.join(",") });
  }
  if (source.dirtyNote) {
    metadataProperties.push({ name: "ocu:sourceDirtyNote", value: source.dirtyNote });
  }

  const metadata = {
    tools: {
      components: [
        {
          type: "application",
          name: "ocu-sbom-generator",
          version: TOOL_VERSION,
        },
      ],
    },
    component: productComponent,
    properties: metadataProperties,
  };
  if (timestamp) {
    metadata.timestamp = timestamp;
  }

  const components = [
    ...artifactComponents,
    helperComponent,
    electronHostComponent,
    ...goComponents,
    ...npmComponents,
  ].sort((left, right) => compareText(left["bom-ref"], right["bom-ref"]));

  const artifactRefs = artifactComponents.map((component) => component["bom-ref"]);
  const goRefs = goComponents.map((component) => component["bom-ref"]);
  const npmRefs = npmComponents.map((component) => component["bom-ref"]);

  const dependencies = [];
  dependencies.push({
    ref: productRef,
    dependsOn: [...artifactRefs, helperComponent["bom-ref"], electronHostComponent["bom-ref"]].sort(
      compareText,
    ),
  });
  for (const artifact of artifacts) {
    let dependsOn = [];
    if (artifact.role === "runtime") {
      dependsOn = goRefs;
    } else if (artifact.role === "helper") {
      dependsOn = [helperComponent["bom-ref"]];
    }
    dependencies.push({ ref: `artifact:${artifact.path}`, dependsOn: [...dependsOn].sort(compareText) });
  }
  dependencies.push({ ref: helperComponent["bom-ref"], dependsOn: [] });
  dependencies.push({ ref: electronHostComponent["bom-ref"], dependsOn: [...npmRefs].sort(compareText) });
  for (const component of [...goComponents, ...npmComponents]) {
    dependencies.push({ ref: component["bom-ref"], dependsOn: [] });
  }
  dependencies.sort((left, right) => compareText(left.ref, right.ref));

  const serialMaterial = stableStringify({ metadata, components, dependencies });
  const serialNumber = `urn:uuid:${formatUuidFromHash(sha256Hex(serialMaterial))}`;

  return {
    bomFormat: "CycloneDX",
    specVersion: "1.5",
    serialNumber,
    version: 1,
    metadata,
    components,
    dependencies,
  };
}

function main() {
  const { options } = parseCliArgs(process.argv.slice(2), {
    valueOptions: [
      "repo",
      "dist-dir",
      "arch",
      "source-commit",
      "timestamp",
      "out",
    ],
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
  const sbom = buildSbom({ repoRoot, distDir, arch, source, timestamp });
  const text = `${JSON.stringify(sbom, null, 2)}\n`;
  assertNoMachinePathsInOutput(text, [repoRoot, distDir, process.cwd()]);
  if (options.out) {
    const outPath = path.resolve(process.cwd(), options.out);
    writeOutputFile(outPath, text);
    process.stderr.write(
      `[generate-sbom] wrote ${path.basename(outPath)} (${sbom.components.length} components, ${sbom.metadata.properties.find((p) => p.name === "ocu:artifactCount").value} artifacts)\n`,
    );
  } else {
    process.stdout.write(text);
  }
}

try {
  main();
} catch (error) {
  process.stderr.write(`generate-sbom: ${error.message}\n`);
  process.exitCode = 1;
}
