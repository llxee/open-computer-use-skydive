import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");
const sbomScript = path.join(here, "generate-sbom.mjs");
const provenanceScript = path.join(here, "generate-provenance.mjs");
const COMMIT = "0123456789abcdef0123456789abcdef01234567";
const DETACHED_COMMIT = "fedcba9876543210fedcba9876543210fedcba98";

function sha256(value) {
  return createHash("sha256").update(value).digest("hex");
}

function writeFixtureFile(root, relativePath, content) {
  const file = path.join(root, ...relativePath.split("/"));
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, content);
}

function runNode(script, args) {
  return spawnSync(process.execPath, [script, ...args], { encoding: "utf8" });
}

function createFixtureRepo({ runtime = true, helper = true, git = "ref" } = {}) {
  const dir = mkdtempSync(path.join(os.tmpdir(), "ocu-supply-chain-"));
  writeFixtureFile(
    dir,
    "plugins/open-computer-use/.codex-plugin/plugin.json",
    JSON.stringify(
      {
        name: "open-computer-use",
        version: "1.2.3",
        license: "MIT",
        repository: "https://github.com/iFurySt/open-computer-use",
      },
      null,
      2,
    ),
  );
  writeFixtureFile(dir, ".go-version", "1.26.1\n");
  writeFixtureFile(
    dir,
    "apps/OpenComputerUseWindows/go.mod",
    [
      "module example.com/ocu/windows",
      "",
      "go 1.24.0",
      "",
      "require (",
      "\tgithub.com/example/direct v1.2.3",
      "\tgolang.org/x/sys v0.41.0",
      ")",
      "",
      "require (",
      "\tgithub.com/example/indirect v0.9.0 // indirect",
      ")",
      "",
    ].join("\n"),
  );
  writeFixtureFile(
    dir,
    "apps/OpenComputerUseWindows/go.sum",
    [
      "github.com/example/direct v1.2.3 h1:directhash=",
      "github.com/example/direct v1.2.3/go.mod h1:directmodal=",
      "github.com/example/indirect v0.9.0 h1:indirecthash=",
      "github.com/example/indirect v0.9.0/go.mod h1:indirectmodal=",
      "github.com/example/testonly v0.1.0 h1:testonlyhash=",
      "github.com/example/testonly v0.1.0/go.mod h1:testonlymodal=",
      "golang.org/x/sys v0.41.0 h1:syshash=",
      "",
    ].join("\n"),
  );
  writeFixtureFile(
    dir,
    "apps/OpenComputerUseNativeWindows/src/version.h",
    [
      "#pragma once",
      'inline constexpr const char* kHelperVersion = "0.1.0";',
      'inline constexpr const char* kApiVersion = "0.1";',
      'inline constexpr const char* kProtocolVersion = "0.1";',
      "",
    ].join("\n"),
  );
  writeFixtureFile(
    dir,
    "clients/electron/package.json",
    JSON.stringify(
      {
        name: "fixture-electron-host",
        version: "0.0.0",
        private: true,
        devDependencies: { electron: "45.7.0" },
      },
      null,
      2,
    ),
  );
  writeFixtureFile(
    dir,
    "clients/electron/package-lock.json",
    JSON.stringify(
      {
        name: "fixture-electron-host",
        version: "0.0.0",
        lockfileVersion: 3,
        packages: {
          "": { name: "fixture-electron-host", version: "0.0.0" },
          "node_modules/electron": {
            version: "45.7.0",
            dev: true,
            license: "MIT",
            integrity: "sha512-electronintegrity==",
            resolved: "https://registry.npmjs.org/electron/-/electron-45.7.0.tgz",
          },
          "node_modules/@scope/pkg": {
            version: "1.0.0",
            dev: true,
            license: "Apache-2.0",
            integrity: "sha512-scopeintegrity==",
          },
        },
      },
      null,
      2,
    ),
  );
  const runtimeBytes = Buffer.from("fixture-runtime-binary");
  const helperBytes = Buffer.from("fixture-native-helper-binary");
  mkdirSync(path.join(dir, "dist", "windows", "amd64"), { recursive: true });
  if (runtime) {
    writeFixtureFile(dir, "dist/windows/amd64/open-computer-use.exe", runtimeBytes);
  }
  if (helper) {
    writeFixtureFile(dir, "dist/windows/amd64/ocu-native-helper.exe", helperBytes);
  }
  if (git === "ref") {
    writeFixtureFile(dir, ".git/HEAD", "ref: refs/heads/main\n");
    writeFixtureFile(dir, ".git/refs/heads/main", `${COMMIT}\n`);
  } else if (git === "detached") {
    writeFixtureFile(dir, ".git/HEAD", `${DETACHED_COMMIT}\n`);
  }
  return {
    dir,
    distDir: path.join(dir, "dist", "windows", "amd64"),
    runtimeBytes,
    helperBytes,
  };
}

function withFixture(options, callback) {
  const fixture = createFixtureRepo(options);
  try {
    return callback(fixture);
  } finally {
    rmSync(fixture.dir, { recursive: true, force: true });
  }
}

function assertNoMachinePaths(text, fixture) {
  for (const forbidden of [
    fixture.dir,
    fixture.dir.replace(/\\/g, "/"),
    JSON.stringify(fixture.dir).slice(1, -1),
    fixture.distDir,
    JSON.stringify(fixture.distDir).slice(1, -1),
  ]) {
    assert.equal(text.includes(forbidden), false, `output leaked machine path ${forbidden}`);
  }
  assert.equal(/[A-Za-z]:\\/.test(text), false, "output leaked a Windows drive path");
}

function checkXmlWellFormed(xml) {
  const stack = [];
  let index = 0;
  while (index < xml.length) {
    const lt = xml.indexOf("<", index);
    const text = lt < 0 ? xml.slice(index) : xml.slice(index, lt);
    if (stack.length === 0 && text.trim() !== "") {
      throw new Error(`Unexpected text outside elements: ${text.trim().slice(0, 40)}`);
    }
    if (lt < 0) break;
    if (xml.startsWith("<!--", lt)) {
      const end = xml.indexOf("-->", lt + 4);
      if (end < 0) throw new Error("Unterminated XML comment");
      index = end + 3;
      continue;
    }
    if (xml.startsWith("<?", lt)) {
      const end = xml.indexOf("?>", lt + 2);
      if (end < 0) throw new Error("Unterminated XML processing instruction");
      index = end + 2;
      continue;
    }
    const gt = xml.indexOf(">", lt + 1);
    if (gt < 0) throw new Error("Unterminated XML tag");
    let body = xml.slice(lt + 1, gt).trim();
    index = gt + 1;
    if (body.startsWith("/")) {
      const name = body.slice(1).trim();
      const open = stack.pop();
      if (open !== name) throw new Error(`Mismatched closing tag </${name}> for <${open}>`);
      continue;
    }
    const selfClosing = body.endsWith("/");
    if (selfClosing) body = body.slice(0, -1).trim();
    const nameMatch = body.match(/^([A-Za-z_][\w:.-]*)/);
    if (!nameMatch) throw new Error(`Invalid XML tag: <${body}>`);
    const name = nameMatch[1];
    const attributeText = body.slice(name.length);
    const attributePattern = /\s+([A-Za-z_][\w:.-]*)\s*=\s*"([^"]*)"/g;
    let consumed = 0;
    for (const match of attributeText.matchAll(attributePattern)) {
      if (match.index !== consumed) throw new Error(`Malformed attributes in <${name}>`);
      consumed += match[0].length;
    }
    if (attributeText.slice(consumed).trim() !== "") {
      throw new Error(`Malformed attributes in <${name}>`);
    }
    if (!selfClosing) stack.push(name);
  }
  if (stack.length > 0) throw new Error(`Unclosed XML tags: ${stack.join(",")}`);
}

function assertWorkflowYamlShape(text) {
  assert.equal(text.includes("\t"), false, "workflow must not contain tabs");
  assert.equal(text.includes("\r"), false, "workflow must use LF line endings");
  const lines = text.split("\n");
  assert.equal(lines.at(-1), "", "workflow must end with a newline");
  const topLevelKeys = [];
  let blockIndent = null;
  for (let index = 0; index < lines.length - 1; index += 1) {
    const line = lines[index];
    const lineNumber = index + 1;
    if (line.trim() === "") continue;
    const indent = line.length - line.trimStart().length;
    if (blockIndent !== null) {
      if (indent > blockIndent) continue;
      blockIndent = null;
    }
    if (indent === 0) {
      const match = line.match(/^([A-Za-z0-9_.-]+):(?:\s.*)?$/);
      assert.ok(match, `line ${lineNumber}: expected a top-level mapping key`);
      topLevelKeys.push(match[1]);
      continue;
    }
    assert.equal(indent % 2, 0, `line ${lineNumber}: expected even indentation`);
    const keyLike = /^\s*(?:-\s+)?[A-Za-z0-9_.-]+:(?:\s.*)?$/.test(line);
    const listOnly = /^\s*-\s+\S.*$/.test(line);
    assert.ok(keyLike || listOnly, `line ${lineNumber}: unexpected YAML construct: ${line}`);
    if (/^\s*(?:-\s+)?[A-Za-z0-9_.-]+:\s*[|>]\s*$/.test(line)) {
      blockIndent = indent;
    }
  }
  assert.deepEqual(topLevelKeys.sort(), ["concurrency", "jobs", "name", "on", "permissions"]);
}

test("SBOM is deterministic, hashes artifacts, and emits no machine paths", () => {
  withFixture({}, (fixture) => {
    const out1 = path.join(fixture.dir, "out", "sbom1.json");
    const out2 = path.join(fixture.dir, "out", "sbom2.json");
    const baseArgs = [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ];
    const first = runNode(sbomScript, [...baseArgs, "--out", out1]);
    assert.equal(first.status, 0, first.stderr);
    const second = runNode(sbomScript, [...baseArgs, "--out", out2]);
    assert.equal(second.status, 0, second.stderr);
    const text = readFileSync(out1, "utf8");
    assert.equal(text, readFileSync(out2, "utf8"), "SBOM output must be byte-identical");

    const stdoutRun = runNode(sbomScript, baseArgs);
    assert.equal(stdoutRun.status, 0, stdoutRun.stderr);
    assert.equal(stdoutRun.stdout, text, "stdout mode must match --out file content");

    const sbom = JSON.parse(text);
    assert.equal(sbom.bomFormat, "CycloneDX");
    assert.equal(sbom.specVersion, "1.5");
    assert.match(
      sbom.serialNumber,
      /^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
    );
    assert.equal(sbom.metadata.timestamp, undefined);
    assert.equal(sbom.metadata.component.name, "open-computer-use");
    assert.equal(sbom.metadata.component.version, "1.2.3");
    assert.deepEqual(sbom.metadata.component.licenses, [{ license: { id: "MIT" } }]);

    const properties = Object.fromEntries(
      sbom.metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(properties["ocu:arch"], "amd64");
    assert.equal(properties["ocu:sourceCommit"], COMMIT);
    assert.equal(properties["ocu:sourceCommitSource"], "git-metadata");
    assert.equal(properties["ocu:sourceDirty"], "false");
    assert.equal(properties["ocu:staticOnly"], "true");
    assert.equal(properties["ocu:signed"], "false");
    assert.equal(properties["ocu:signingStatus"], "unsigned-static-only");
    assert.equal(properties["ocu:goToolchain"], "1.26.1");
    assert.equal(properties["ocu:goModuleDirective"], "1.24.0");
    assert.equal(properties["ocu:helperVersion"], "0.1.0");
    assert.equal(properties["ocu:helperApiVersion"], "0.1");
    assert.equal(properties["ocu:helperProtocolVersion"], "0.1");
    assert.equal(properties["ocu:electronPinned"], "45.7.0");
    assert.equal(properties["ocu:layoutComplete"], "true");
    assert.equal(properties["ocu:artifactCount"], "2");
    assert.equal(properties["ocu:missingArtifacts"], undefined);

    const runtime = sbom.components.find((c) => c["bom-ref"] === "artifact:open-computer-use.exe");
    assert.ok(runtime, "runtime artifact component is missing");
    assert.equal(runtime.type, "file");
    assert.equal(runtime.hashes[0].alg, "SHA-256");
    assert.equal(runtime.hashes[0].content, sha256(fixture.runtimeBytes));
    assert.equal(
      runtime.properties.find((p) => p.name === "ocu:artifact.sizeBytes").value,
      String(fixture.runtimeBytes.length),
    );
    assert.equal(
      runtime.properties.find((p) => p.name === "ocu:artifact.role").value,
      "runtime",
    );
    const helper = sbom.components.find((c) => c["bom-ref"] === "artifact:ocu-native-helper.exe");
    assert.ok(helper, "helper artifact component is missing");
    assert.equal(helper.hashes[0].content, sha256(fixture.helperBytes));

    const direct = sbom.components.find((c) => c["bom-ref"].startsWith("go:") && c.name === "github.com/example/direct");
    assert.ok(direct, "direct Go module component is missing");
    assert.equal(direct.version, "v1.2.3");
    assert.equal(direct.purl, "pkg:golang/github.com/example/direct@v1.2.3");
    assert.equal(direct.properties.find((p) => p.name === "ocu:go.indirect").value, "false");
    assert.equal(direct.properties.find((p) => p.name === "ocu:go.requireListed").value, "true");
    assert.equal(direct.properties.find((p) => p.name === "ocu:go.sum.h1").value, "h1:directhash=");

    const indirect = sbom.components.find((c) => c["bom-ref"].startsWith("go:") && c.name === "github.com/example/indirect");
    assert.ok(indirect, "indirect Go module component is missing");
    assert.equal(indirect.properties.find((p) => p.name === "ocu:go.indirect").value, "true");

    const testOnly = sbom.components.find((c) => c["bom-ref"].startsWith("go:") && c.name === "github.com/example/testonly");
    assert.ok(testOnly, "go.sum-only module component is missing");
    assert.equal(testOnly.properties.find((p) => p.name === "ocu:go.requireListed").value, "false");
    assert.equal(testOnly.properties.find((p) => p.name === "ocu:go.sum.h1").value, "h1:testonlyhash=");

    const npmNames = sbom.components
      .filter((c) => c["bom-ref"].startsWith("npm:"))
      .map((c) => c.name)
      .sort();
    assert.deepEqual(npmNames, ["@scope/pkg", "electron"]);
    const scopedPackage = sbom.components.find((c) => c.name === "@scope/pkg");
    assert.ok(scopedPackage, "scoped npm component is missing");
    assert.equal(scopedPackage.purl, "pkg:npm/%40scope/pkg@1.0.0");
    const electronPackage = sbom.components.find((c) => c["bom-ref"] === "npm:node_modules/electron@45.7.0");
    assert.ok(electronPackage, "electron npm component is missing");
    assert.equal(electronPackage.version, "45.7.0");
    assert.equal(electronPackage.purl, "pkg:npm/electron@45.7.0");
    assert.equal(electronPackage.properties.find((p) => p.name === "ocu:npm.integrity").value, "sha512-electronintegrity==");
    assert.equal(electronPackage.properties.find((p) => p.name === "ocu:npm.dev").value, "true");

    const helperMetadata = sbom.components.find((c) => c["bom-ref"] === "component:ocu-native-helper");
    assert.ok(helperMetadata);
    assert.equal(helperMetadata.version, "0.1.0");

    const refs = sbom.components.map((c) => c["bom-ref"]);
    assert.equal(new Set(refs).size, refs.length, "bom-ref values must be unique");
    const dependencyRefs = new Set(sbom.dependencies.map((d) => d.ref));
    for (const dependency of sbom.dependencies) {
      for (const target of dependency.dependsOn) {
        assert.ok(dependencyRefs.has(target), `dependency target ${target} is not declared`);
      }
    }

    assertNoMachinePaths(text, fixture);
    assertNoMachinePaths(stdoutRun.stdout, fixture);
  });
});

test("SBOM timestamp is opt-in and invalid options are rejected", () => {
  withFixture({}, (fixture) => {
    const args = [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      COMMIT.toUpperCase(),
      "--timestamp",
      "2026-12-20T00:00:00Z",
    ];
    const first = runNode(sbomScript, args);
    assert.equal(first.status, 0, first.stderr);
    const sbom = JSON.parse(first.stdout);
    assert.equal(sbom.metadata.timestamp, "2026-12-20T00:00:00.000Z");
    const second = runNode(sbomScript, args);
    assert.equal(second.stdout, first.stdout, "timestamped SBOM must still be deterministic");

    const dirtyRun = runNode(sbomScript, [...args, "--dirty"]);
    assert.equal(dirtyRun.status, 0, dirtyRun.stderr);
    const dirtyProps = Object.fromEntries(
      JSON.parse(dirtyRun.stdout).metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(dirtyProps["ocu:sourceDirty"], "true");
    assert.match(dirtyProps["ocu:sourceDirtyNote"], /--dirty/);

    const overrideRun = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      COMMIT,
    ]);
    assert.equal(overrideRun.status, 0, overrideRun.stderr);
    const overrideProps = Object.fromEntries(
      JSON.parse(overrideRun.stdout).metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(overrideProps["ocu:sourceCommitSource"], "argument");
    assert.equal(overrideProps["ocu:sourceDirty"], "false");
    assert.match(overrideProps["ocu:sourceDirtyNote"], /--source-commit/);

    const badTimestamp = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      COMMIT,
      "--timestamp",
      "not-a-timestamp",
    ]);
    assert.notEqual(badTimestamp.status, 0);
    assert.match(badTimestamp.stderr, /--timestamp/);

    const badCommit = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      "xyz",
    ]);
    assert.notEqual(badCommit.status, 0);
    assert.match(badCommit.stderr, /40-character/);

    const unknownOption = runNode(sbomScript, ["--nope"]);
    assert.notEqual(unknownOption.status, 0);
    assert.match(unknownOption.stderr, /Unknown option/);
  });
});

test("SBOM reports incomplete layouts and missing distributions honestly", () => {
  withFixture({ helper: false }, (fixture) => {
    const result = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      COMMIT,
    ]);
    assert.equal(result.status, 0, result.stderr);
    const sbom = JSON.parse(result.stdout);
    const properties = Object.fromEntries(
      sbom.metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(properties["ocu:layoutComplete"], "false");
    assert.equal(properties["ocu:missingArtifacts"], "ocu-native-helper.exe");
    assert.equal(
      sbom.components.some((c) => c["bom-ref"] === "artifact:ocu-native-helper.exe"),
      false,
    );
  });

  withFixture({ helper: false, runtime: false }, (fixture) => {
    const result = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--source-commit",
      COMMIT,
    ]);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /no files/);
  });

  withFixture({}, (fixture) => {
    const missing = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      path.join(fixture.dir, "dist", "windows", "does-not-exist"),
      "--arch",
      "amd64",
      "--source-commit",
      COMMIT,
    ]);
    assert.notEqual(missing.status, 0);
    assert.match(missing.stderr, /Artifact directory not found/);
  });
});

test("source commit is read statically from .git metadata when not passed", () => {
  withFixture({ git: "ref" }, (fixture) => {
    const result = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ]);
    assert.equal(result.status, 0, result.stderr);
    const properties = Object.fromEntries(
      JSON.parse(result.stdout).metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(properties["ocu:sourceCommit"], COMMIT);
  });

  withFixture({ git: "detached" }, (fixture) => {
    const result = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ]);
    assert.equal(result.status, 0, result.stderr);
    const properties = Object.fromEntries(
      JSON.parse(result.stdout).metadata.properties.map((property) => [property.name, property.value]),
    );
    assert.equal(properties["ocu:sourceCommit"], DETACHED_COMMIT);
  });

  withFixture({ git: "none" }, (fixture) => {
    const result = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ]);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /--source-commit/);
  });
});

test("unsupported go.mod replace and exclude directives are rejected", () => {
  withFixture({}, (fixture) => {
    const goModPath = path.join(fixture.dir, "apps", "OpenComputerUseWindows", "go.mod");
    const base = readFileSync(goModPath, "utf8");
    for (const directive of [
      "replace github.com/example/direct => github.com/example/fork v1.2.3",
      "exclude github.com/example/direct v1.2.3",
      "replace (",
    ]) {
      writeFileSync(goModPath, `${base}\n${directive}\n`);
      const result = runNode(sbomScript, [
        "--repo",
        fixture.dir,
        "--dist-dir",
        fixture.distDir,
        "--arch",
        "amd64",
        "--source-commit",
        COMMIT,
      ]);
      assert.notEqual(result.status, 0, `${directive} must be rejected`);
      assert.match(result.stderr, /Unsupported go\.mod directive/);
    }
  });
});

test("provenance manifest is deterministic, links the SBOM, and stays offline", () => {
  withFixture({}, (fixture) => {
    const sbomPath = path.join(fixture.dir, "out", "sbom.json");
    const sbomRun = runNode(sbomScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
      "--out",
      sbomPath,
    ]);
    assert.equal(sbomRun.status, 0, sbomRun.stderr);

    const args = [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
      "--source-commit",
      COMMIT,
      "--sbom",
      sbomPath,
    ];
    const first = runNode(provenanceScript, args);
    assert.equal(first.status, 0, first.stderr);
    const second = runNode(provenanceScript, args);
    assert.equal(first.stdout, second.stdout, "provenance output must be byte-identical");

    const provenance = JSON.parse(first.stdout);
    assert.equal(provenance.schemaVersion, "1.0");
    assert.equal(provenance.subject.name, "open-computer-use");
    assert.equal(provenance.subject.version, "1.2.3");
    assert.equal(provenance.subject.repository, "https://github.com/iFurySt/open-computer-use");
    assert.equal(provenance.source.commit, COMMIT);
    assert.equal(provenance.source.commitSource, "argument");
    assert.equal(provenance.source.dirty, false);
    assert.match(provenance.source.dirtyNote, /--source-commit/);
    assert.equal(provenance.staticOnly, true);
    assert.equal(provenance.signing.signed, false);
    assert.equal(provenance.signing.status, "unsigned-static-only");
    assert.equal(provenance.build.os, process.platform);
    assert.equal(provenance.build.arch, "amd64");
    assert.equal(provenance.build.goToolchain, "1.26.1");
    assert.equal(provenance.build.goModuleDirective, "1.24.0");
    assert.equal(provenance.build.helperVersion, "0.1.0");
    assert.equal(provenance.build.helperApiVersion, "0.1");
    assert.equal(provenance.build.electronHost.name, "fixture-electron-host");
    assert.equal(provenance.build.electronHost.electron, "45.7.0");
    assert.equal(provenance.layoutComplete, true);
    assert.deepEqual(provenance.missingArtifacts, []);
    assert.deepEqual(provenance.artifacts, [
      {
        path: "ocu-native-helper.exe",
        role: "helper",
        sizeBytes: fixture.helperBytes.length,
        sha256: sha256(fixture.helperBytes),
      },
      {
        path: "open-computer-use.exe",
        role: "runtime",
        sizeBytes: fixture.runtimeBytes.length,
        sha256: sha256(fixture.runtimeBytes),
      },
    ]);
    assert.equal(provenance.sbom.file, "sbom.json");
    assert.equal(provenance.sbom.sha256, sha256(readFileSync(sbomPath)));
    assert.equal(provenance.timestamp, undefined);
    assertNoMachinePaths(first.stdout, fixture);
    assert.equal(first.stdout.includes(fixture.dir), false);

    const timestamped = runNode(provenanceScript, [
      ...args,
      "--timestamp",
      "2026-12-20T00:00:00Z",
    ]);
    assert.equal(timestamped.status, 0, timestamped.stderr);
    assert.equal(JSON.parse(timestamped.stdout).timestamp, "2026-12-20T00:00:00.000Z");

    const dirty = runNode(provenanceScript, [...args, "--dirty"]);
    assert.equal(dirty.status, 0, dirty.stderr);
    const dirtyProvenance = JSON.parse(dirty.stdout);
    assert.equal(dirtyProvenance.source.dirty, true);
    assert.match(dirtyProvenance.source.dirtyNote, /--dirty/);

    const missingSbom = runNode(provenanceScript, [
      ...args,
      "--sbom",
      path.join(fixture.dir, "out", "missing-sbom.json"),
    ]);
    assert.notEqual(missingSbom.status, 0);
    assert.match(missingSbom.stderr, /SBOM file not found/);
  });
});

test("provenance resolves the commit statically and reports incomplete layouts", () => {
  withFixture({ helper: false }, (fixture) => {
    const result = runNode(provenanceScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ]);
    assert.equal(result.status, 0, result.stderr);
    const provenance = JSON.parse(result.stdout);
    assert.equal(provenance.source.commit, COMMIT);
    assert.equal(provenance.source.commitSource, "git-metadata");
    assert.equal(provenance.source.dirty, false);
    assert.equal(provenance.source.dirtyNote, null);
    assert.equal(provenance.layoutComplete, false);
    assert.deepEqual(provenance.missingArtifacts, ["ocu-native-helper.exe"]);
    assert.deepEqual(
      provenance.artifacts.map((artifact) => artifact.path),
      ["open-computer-use.exe"],
    );
  });

  withFixture({ git: "none" }, (fixture) => {
    const result = runNode(provenanceScript, [
      "--repo",
      fixture.dir,
      "--dist-dir",
      fixture.distDir,
      "--arch",
      "amd64",
    ]);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /--source-commit/);
  });
});

test("MSIX manifest XML, layout JSON, and placeholder assets are structurally consistent", () => {
  const manifestPath = path.join(repoRoot, "packaging", "windows", "AppxManifest.xml");
  const layoutPath = path.join(repoRoot, "packaging", "windows", "package-layout.json");
  const manifestXml = readFileSync(manifestPath, "utf8");
  checkXmlWellFormed(manifestXml);

  for (const needle of [
    'Name="iFurySt.OpenComputerUse"',
    'ProcessorArchitecture="x64"',
    'Version="1.1.7.0"',
    'Executable="open-computer-use.exe"',
    'EntryPoint="Windows.FullTrustApplication"',
    'Alias="open-computer-use.exe"',
    'Category="windows.appExecutionAlias"',
    'Name="runFullTrust"',
    'TargetDeviceFamily Name="Windows.Desktop"',
    'MinVersion="10.0.19041.0"',
  ]) {
    assert.ok(manifestXml.includes(needle), `AppxManifest.xml is missing ${needle}`);
  }

  const layout = JSON.parse(readFileSync(layoutPath, "utf8"));
  assert.equal(layout.schemaVersion, "1.0");
  assert.equal(layout.identityName, "iFurySt.OpenComputerUse");
  assert.equal(layout.installScope, "per-user");
  assert.deepEqual(layout.architectures, ["amd64", "arm64"]);
  assert.deepEqual(layout.msixArchitectureMap, { amd64: "x64", arm64: "arm64" });
  assert.equal(layout.signing.requiredForRelease, true);
  assert.equal(layout.signing.certificateInRepo, false);
  assert.ok(layout.userDataDirectory.includes("%LOCALAPPDATA%\\OpenComputerUse"));
  assert.deepEqual(
    layout.artifacts.map((artifact) => [artifact.path, artifact.role, artifact.required]),
    [
      ["open-computer-use.exe", "runtime", true],
      ["ocu-native-helper.exe", "helper", true],
    ],
  );
  assert.equal(layout.electronHost.sourcePath, "clients/electron");
  assert.equal(layout.electronHost.bundledElectronRuntime, false);

  const layoutAliases = layout.aliases.map((entry) => entry.alias);
  assert.deepEqual(layoutAliases, ["open-computer-use.exe"]);
  for (const alias of layoutAliases) {
    assert.ok(manifestXml.includes(`Alias="${alias}"`), `manifest missing alias ${alias}`);
  }
  const commands = layout.entryPoints.map((entry) => entry.command.join(" "));
  for (const expected of [
    "open-computer-use.exe mcp",
    "open-computer-use.exe runtime serve",
    "open-computer-use.exe runtime status",
    "open-computer-use.exe runtime stop",
  ]) {
    assert.ok(commands.includes(expected), `layout missing entry point ${expected}`);
  }

  const assetDimensions = {
    "Square44x44Logo.png": [44, 44],
    "Square150x150Logo.png": [150, 150],
    "Wide310x150Logo.png": [310, 150],
    "Square310x310Logo.png": [310, 310],
  };
  for (const [name, [width, height]] of Object.entries(assetDimensions)) {
    assert.ok(manifestXml.includes(`Assets\\${name}`), `manifest does not reference ${name}`);
    const bytes = readFileSync(path.join(repoRoot, "packaging", "windows", "Assets", name));
    assert.deepEqual(
      Array.from(bytes.subarray(0, 8)),
      [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a],
      `${name} is not a PNG`,
    );
    assert.equal(bytes.readUInt32BE(16), width, `${name} width`);
    assert.equal(bytes.readUInt32BE(20), height, `${name} height`);
  }
});

test("static CI workflow is structurally valid and pinned", () => {
  const workflowPath = path.join(repoRoot, ".github", "workflows", "windows-static-supply-chain.yml");
  const text = readFileSync(workflowPath, "utf8");
  assertWorkflowYamlShape(text);

  assert.equal(/\bpull_request_target\b/.test(text), false);
  assert.equal(/secrets\./.test(text), false);
  assert.match(text, /^permissions:\n  contents: read$/m);
  assert.match(text, /^\s+runs-on: windows-2025$/m);
  assert.match(text, /^\s+workflow_dispatch:$/m);

  const usesLines = text.split("\n").filter((line) => /^\s*(?:-\s+)?uses:\s*/.test(line));
  assert.ok(usesLines.length >= 4, "expected checkout/setup actions/upload-artifact");
  for (const line of usesLines) {
    assert.match(line, /uses:\s+\S+@[0-9a-f]{40}(?:\s|$)/, `action is not pinned to a commit SHA: ${line}`);
  }
  for (const needle of [
    "scripts/supply-chain/Test-SupplyChainStatic.ps1",
    "scripts/node-repl/*.test.mjs",
    "scripts/supply-chain/*.test.mjs",
    "go vet ./...",
    "go test ./internal/rtcore ./internal/helperipc ./internal/rtmedia ./internal/agentbackend ./internal/localstate ./internal/overlay ./internal/input ./internal/rtproto",
    "go test ./internal/runtimecmd -run",
    "node --check",
    "node-version-file: scripts/supply-chain/node-version.txt",
    ".go-version",
    "scripts/build-open-computer-use-native-windows.ps1",
    "go build -trimpath",
    "scripts/supply-chain/generate-sbom.mjs",
    "scripts/supply-chain/generate-provenance.mjs",
    "scripts/supply-chain/build-msix.ps1",
    "-ValidateOnly",
    "actions/upload-artifact@",
  ]) {
    assert.ok(text.includes(needle), `workflow missing ${needle}`);
  }
  assert.equal(/node-version:\s*['"]?24['"]?\s*$/m.test(text), false, "Node version must not float at major 24");
  const nodeVersionFile = readFileSync(
    path.join(repoRoot, "scripts", "supply-chain", "node-version.txt"),
    "utf8",
  ).trim();
  assert.match(nodeVersionFile, /^\d+\.\d+\.\d+$/, "pinned Node version must be exact semver");
});

test("supply-chain and packaging sources contain no hardcoded machine paths or secrets", () => {
  const files = [
    "scripts/supply-chain/lib.mjs",
    "scripts/supply-chain/generate-sbom.mjs",
    "scripts/supply-chain/generate-provenance.mjs",
    "scripts/supply-chain/build-msix.ps1",
    "scripts/supply-chain/Test-SupplyChainStatic.ps1",
    "packaging/windows/AppxManifest.xml",
    "packaging/windows/package-layout.json",
    "packaging/windows/README.md",
  ];
  for (const relative of files) {
    const text = readFileSync(path.join(repoRoot, ...relative.split("/")), "utf8");
    assert.equal(/\b[A-Za-z]:\\(?:Users|1\\ocu)\\/.test(text), false, `${relative} contains a machine path`);
    assert.equal(/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(text), false, `${relative} contains a private key`);
  }
  const buildMsix = readFileSync(path.join(repoRoot, "scripts", "supply-chain", "build-msix.ps1"), "utf8");
  assert.ok(buildMsix.includes("#requires -Version 7.0"));
  assert.ok(buildMsix.includes("OCU_MSIX_CERT_PASSWORD"));
  assert.ok(buildMsix.includes("-ValidateOnly"));
  assert.equal(/'\/p'\s*,/.test(buildMsix), false, "signtool password /p argv must not be used");
  assert.ok(buildMsix.includes("Import-PfxCertificate"));
  assert.ok(buildMsix.includes("ConvertTo-SecureString"));
  assert.ok(buildMsix.includes("'/sha1'"));
  assert.ok(buildMsix.includes("Cert:\\CurrentUser\\My"));
  assert.ok(buildMsix.includes("finally"));
  const staticChecks = readFileSync(
    path.join(repoRoot, "scripts", "supply-chain", "Test-SupplyChainStatic.ps1"),
    "utf8",
  );
  assert.ok(staticChecks.includes("ParseFile"));
  assert.ok(staticChecks.includes("XmlDocument"));
});
