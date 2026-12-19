// Shared, dependency-free helpers for the MD-6 static supply-chain generators.
// Uses only the Node.js standard library; no network access and no machine-specific output.

import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const TOOL_VERSION = "0.1.0";

export const REPO_PATHS = {
  pluginManifest: ["plugins", "open-computer-use", ".codex-plugin", "plugin.json"],
  goMod: ["apps", "OpenComputerUseWindows", "go.mod"],
  goSum: ["apps", "OpenComputerUseWindows", "go.sum"],
  goVersionFile: [".go-version"],
  helperVersionHeader: ["apps", "OpenComputerUseNativeWindows", "src", "version.h"],
  electronPackage: ["clients", "electron", "package.json"],
  electronLock: ["clients", "electron", "package-lock.json"],
};

export const EXPECTED_ARTIFACTS = [
  { path: "open-computer-use.exe", role: "runtime", required: true },
  { path: "ocu-native-helper.exe", role: "helper", required: true },
];

export function scriptRepoRoot(importMetaUrl) {
  return path.resolve(path.dirname(fileURLToPath(importMetaUrl)), "..", "..");
}

export function compareText(left, right) {
  if (left === right) return 0;
  return left < right ? -1 : 1;
}

export function sha256Hex(value) {
  return createHash("sha256").update(value).digest("hex");
}

export function sha256File(filePath) {
  return sha256Hex(readFileSync(filePath));
}

export function stableStringify(value) {
  if (value === null || typeof value !== "object") {
    return JSON.stringify(value);
  }
  if (Array.isArray(value)) {
    return `[${value.map((item) => stableStringify(item)).join(",")}]`;
  }
  const keys = Object.keys(value).sort(compareText);
  return `{${keys.map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`).join(",")}}`;
}

export function formatUuidFromHash(hashHex) {
  const hex = hashHex.slice(0, 32);
  const chars = hex.split("");
  chars[12] = "5";
  const variant = (Number.parseInt(chars[16], 16) & 0x3) | 0x8;
  chars[16] = variant.toString(16);
  const joined = chars.join("");
  return `${joined.slice(0, 8)}-${joined.slice(8, 12)}-${joined.slice(12, 16)}-${joined.slice(16, 20)}-${joined.slice(20)}`;
}

export function parseCliArgs(argv, { valueOptions = [], booleanOptions = [], allowPositionals = false } = {}) {
  const options = {};
  const positionals = [];
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index];
    if (arg === "-h" || arg === "--help") {
      options.help = true;
      continue;
    }
    if (arg.startsWith("--")) {
      const equalsIndex = arg.indexOf("=");
      const name = equalsIndex >= 0 ? arg.slice(2, equalsIndex) : arg.slice(2);
      if (booleanOptions.includes(name)) {
        if (equalsIndex >= 0) {
          throw new Error(`--${name} does not take a value`);
        }
        options[name] = true;
        continue;
      }
      if (!valueOptions.includes(name)) {
        throw new Error(`Unknown option: --${name}`);
      }
      let value;
      if (equalsIndex >= 0) {
        value = arg.slice(equalsIndex + 1);
      } else {
        index += 1;
        value = argv[index];
        if (value === undefined) {
          throw new Error(`--${name} requires a value`);
        }
      }
      options[name] = value;
      continue;
    }
    if (arg.startsWith("-")) {
      throw new Error(`Unknown option: ${arg}`);
    }
    positionals.push(arg);
  }
  if (positionals.length > 0 && !allowPositionals) {
    throw new Error(`Unexpected argument: ${positionals[0]}`);
  }
  return { options, positionals };
}

export function readJsonFile(filePath, label) {
  let text;
  try {
    text = readFileSync(filePath, "utf8");
  } catch (error) {
    throw new Error(`Unable to read ${label} (${filePath}): ${error.message}`);
  }
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`Invalid JSON in ${label} (${filePath}): ${error.message}`);
  }
}

export function parseGoMod(text) {
  let moduleName = null;
  let goVersion = null;
  const requires = [];
  let inRequireBlock = false;
  let lineNumber = 0;
  for (const rawLine of text.split(/\r?\n/)) {
    lineNumber += 1;
    const indirect = /\/\/\s*indirect\b/.test(rawLine);
    const line = rawLine.replace(/\/\/.*$/, "").trim();
    if (!line) continue;
    if (inRequireBlock) {
      if (line === ")") {
        inRequireBlock = false;
        continue;
      }
      const match = line.match(/^(\S+)\s+(\S+)$/);
      if (!match) {
        throw new Error(`Unsupported go.mod require line ${lineNumber}: ${rawLine.trim()}`);
      }
      requires.push({ module: match[1], version: match[2], indirect });
      continue;
    }
    let match = line.match(/^module\s+(\S+)$/);
    if (match) {
      moduleName = match[1];
      continue;
    }
    match = line.match(/^go\s+(\S+)$/);
    if (match) {
      goVersion = match[1];
      continue;
    }
    if (/^require\s*\($/.test(line)) {
      inRequireBlock = true;
      continue;
    }
    match = line.match(/^require\s+(\S+)\s+(\S+)$/);
    if (match) {
      requires.push({ module: match[1], version: match[2], indirect });
      continue;
    }
    // Unsupported dependency-rewriting directives must not be silently ignored:
    // they change what the SBOM/provenance would claim about resolved modules.
    if (/^(?:replace|exclude)(?:\s|\(|$)/.test(line)) {
      throw new Error(
        `Unsupported go.mod directive on line ${lineNumber}: ${rawLine.trim()} (replace/exclude are rejected)`,
      );
    }
    // Other go.mod directives (toolchain/retract) are not used by this repo.
  }
  if (!moduleName) {
    throw new Error("go.mod is missing a module directive");
  }
  if (!goVersion) {
    throw new Error("go.mod is missing a go directive");
  }
  return { module: moduleName, goVersion, requires };
}

export function parseGoSum(text) {
  const checksums = new Map();
  let lineNumber = 0;
  for (const rawLine of text.split(/\r?\n/)) {
    lineNumber += 1;
    const line = rawLine.trim();
    if (!line) continue;
    const parts = line.split(/\s+/);
    if (parts.length !== 3) {
      throw new Error(`Unsupported go.sum line ${lineNumber}: ${line}`);
    }
    const [moduleName, version, hash] = parts;
    if (version.endsWith("/go.mod")) continue;
    if (!hash.startsWith("h1:")) {
      throw new Error(`Unsupported go.sum hash on line ${lineNumber}: ${hash}`);
    }
    checksums.set(`${moduleName}@${version}`, hash);
  }
  return checksums;
}

export function parseHelperVersionHeader(text) {
  const read = (name) => {
    const match = text.match(new RegExp(`${name}\\s*=\\s*"([^"]+)"`));
    return match ? match[1] : null;
  };
  const version = read("kHelperVersion");
  if (!version) {
    throw new Error("version.h is missing kHelperVersion");
  }
  return {
    version,
    apiVersion: read("kApiVersion"),
    protocolVersion: read("kProtocolVersion"),
  };
}

export function parseNpmLock(lock) {
  if (!lock || typeof lock !== "object" || !lock.packages || typeof lock.packages !== "object") {
    throw new Error("package-lock.json is missing a packages object");
  }
  const packages = [];
  for (const [key, entry] of Object.entries(lock.packages)) {
    if (!key) continue;
    const marker = "node_modules/";
    const index = key.lastIndexOf(marker);
    if (index < 0) {
      throw new Error(`Unsupported package-lock key: ${key}`);
    }
    const name = key.slice(index + marker.length);
    if (!entry || typeof entry !== "object" || typeof entry.version !== "string") {
      throw new Error(`package-lock entry is missing version: ${key}`);
    }
    packages.push({
      path: key,
      name,
      version: entry.version,
      dev: entry.dev === true,
      optional: entry.optional === true,
      license: typeof entry.license === "string" ? entry.license : null,
      integrity: typeof entry.integrity === "string" ? entry.integrity : null,
      resolved: typeof entry.resolved === "string" ? entry.resolved : null,
    });
  }
  packages.sort((left, right) => compareText(left.path, right.path));
  return packages;
}

export function readRepoMetadata(repoRoot) {
  const plugin = readJsonFile(path.join(repoRoot, ...REPO_PATHS.pluginManifest), "plugin manifest");
  if (typeof plugin.version !== "string" || !plugin.version) {
    throw new Error("plugin manifest is missing version");
  }
  const goModText = readFileSync(path.join(repoRoot, ...REPO_PATHS.goMod), "utf8");
  const goSumText = readFileSync(path.join(repoRoot, ...REPO_PATHS.goSum), "utf8");
  const goToolchain = readFileSync(path.join(repoRoot, ...REPO_PATHS.goVersionFile), "utf8").trim();
  if (!/^\d+\.\d+(?:\.\d+)?$/.test(goToolchain)) {
    throw new Error(`.go-version does not contain a Go version: ${JSON.stringify(goToolchain)}`);
  }
  const helper = parseHelperVersionHeader(
    readFileSync(path.join(repoRoot, ...REPO_PATHS.helperVersionHeader), "utf8"),
  );
  const electronPackage = readJsonFile(
    path.join(repoRoot, ...REPO_PATHS.electronPackage),
    "Electron package manifest",
  );
  if (typeof electronPackage.name !== "string" || typeof electronPackage.version !== "string") {
    throw new Error("Electron package manifest is missing name or version");
  }
  const electronLock = readJsonFile(
    path.join(repoRoot, ...REPO_PATHS.electronLock),
    "Electron package-lock.json",
  );
  const electronPackages = parseNpmLock(electronLock);
  const electronDev =
    electronPackage.devDependencies && typeof electronPackage.devDependencies.electron === "string"
      ? electronPackage.devDependencies.electron
      : null;
  return {
    plugin: {
      name: typeof plugin.name === "string" ? plugin.name : "open-computer-use",
      version: plugin.version,
      license: typeof plugin.license === "string" ? plugin.license : null,
      repository: typeof plugin.repository === "string" ? plugin.repository : null,
    },
    go: {
      module: parseGoMod(goModText),
      sum: parseGoSum(goSumText),
      toolchain: goToolchain,
    },
    helper,
    electron: {
      name: electronPackage.name,
      version: electronPackage.version,
      pinnedElectron: electronDev,
      packages: electronPackages,
    },
  };
}

export function roleForArtifact(relPath) {
  const match = EXPECTED_ARTIFACTS.find((entry) => entry.path === relPath);
  if (match) return match.role;
  if (relPath.startsWith("electron/")) return "electron-host";
  return "other";
}

export function listArtifacts(distDir) {
  if (!existsSync(distDir)) {
    throw new Error(`Artifact directory not found: ${distDir}`);
  }
  if (!statSync(distDir).isDirectory()) {
    throw new Error(`Artifact path is not a directory: ${distDir}`);
  }
  const files = [];
  const walk = (absoluteDir, relPrefix) => {
    const entries = readdirSync(absoluteDir, { withFileTypes: true }).sort((left, right) =>
      compareText(left.name, right.name),
    );
    for (const entry of entries) {
      const absolute = path.join(absoluteDir, entry.name);
      const rel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name;
      if (entry.isDirectory()) {
        walk(absolute, rel);
      } else if (entry.isFile()) {
        const data = readFileSync(absolute);
        files.push({
          path: rel,
          role: roleForArtifact(rel),
          sizeBytes: data.length,
          sha256: sha256Hex(data),
        });
      } else if (entry.isSymbolicLink()) {
        throw new Error(`Symlink artifacts are not supported: ${rel}`);
      }
    }
  };
  walk(distDir, "");
  if (files.length === 0) {
    throw new Error(`Artifact directory has no files: ${distDir}`);
  }
  files.sort((left, right) => compareText(left.path, right.path));
  return files;
}

export function layoutStatus(artifactPaths) {
  const present = new Set(artifactPaths);
  const missing = EXPECTED_ARTIFACTS.filter((entry) => entry.required && !present.has(entry.path)).map(
    (entry) => entry.path,
  );
  return { complete: missing.length === 0, missing };
}

export function validateCommit(value) {
  const trimmed = typeof value === "string" ? value.trim().toLowerCase() : "";
  if (!/^[0-9a-f]{40}$/.test(trimmed)) {
    throw new Error("--source-commit must be a 40-character hexadecimal git commit SHA");
  }
  return trimmed;
}

export function encodeNpmPurlName(name) {
  if (typeof name !== "string" || name.length === 0) {
    throw new Error("Invalid npm package name for purl");
  }
  if (name.startsWith("@")) {
    const slash = name.indexOf("/");
    if (slash <= 1 || slash === name.length - 1) {
      throw new Error(`Invalid scoped npm package name for purl: ${name}`);
    }
    const scope = name.slice(1, slash);
    const pkg = name.slice(slash + 1);
    return `%40${encodeURIComponent(scope)}/${encodeURIComponent(pkg)}`;
  }
  return encodeURIComponent(name);
}

export function buildNpmPurl(name, version) {
  return `pkg:npm/${encodeNpmPurlName(name)}@${encodeURIComponent(version)}`;
}

export function resolveSourceMetadata(repoRoot, override, options = {}) {
  const commitSource = override !== undefined ? "argument" : "git-metadata";
  const commit = resolveSourceCommit(repoRoot, override);
  const dirty = isPlainObjectOption(options) && options.dirty === true;
  let dirtyNote = null;
  if (dirty) {
    dirtyNote =
      "working tree marked dirty via --dirty; source commit does not identify exact uncommitted contents";
  } else if (commitSource === "argument") {
    dirtyNote =
      "source commit supplied via --source-commit; working tree contents are not verified against it";
  }
  return { commit, commitSource, dirty, dirtyNote };
}

function isPlainObjectOption(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function resolveSourceCommit(repoRoot, override) {
  if (override !== undefined) {
    return validateCommit(override);
  }
  const dotGit = path.join(repoRoot, ".git");
  if (!existsSync(dotGit)) {
    throw new Error("Cannot resolve source commit: .git is absent; pass --source-commit <40-hex-sha>");
  }
  let gitDir = dotGit;
  let commonDir = dotGit;
  if (statSync(dotGit).isFile()) {
    const match = readFileSync(dotGit, "utf8").trim().match(/^gitdir:\s*(.+)$/i);
    if (!match) {
      throw new Error("Unsupported .git file format");
    }
    gitDir = path.resolve(repoRoot, match[1].trim());
    const commonFile = path.join(gitDir, "commondir");
    commonDir = existsSync(commonFile)
      ? path.resolve(gitDir, readFileSync(commonFile, "utf8").trim())
      : gitDir;
  }
  const headPath = path.join(gitDir, "HEAD");
  if (!existsSync(headPath)) {
    throw new Error("Cannot resolve source commit: .git/HEAD is missing; pass --source-commit <40-hex-sha>");
  }
  const head = readFileSync(headPath, "utf8").trim();
  if (/^[0-9a-f]{40}$/i.test(head)) {
    return head.toLowerCase();
  }
  const refMatch = head.match(/^ref:\s*(.+)$/);
  if (!refMatch) {
    throw new Error("Unsupported .git/HEAD contents");
  }
  const ref = refMatch[1].trim();
  for (const base of [gitDir, commonDir]) {
    const refPath = path.join(base, ...ref.split("/"));
    if (existsSync(refPath)) {
      const sha = readFileSync(refPath, "utf8").trim();
      if (/^[0-9a-f]{40}$/i.test(sha)) {
        return sha.toLowerCase();
      }
    }
  }
  const packedRefsPath = path.join(commonDir, "packed-refs");
  if (existsSync(packedRefsPath)) {
    for (const line of readFileSync(packedRefsPath, "utf8").split(/\r?\n/)) {
      const trimmed = line.trim();
      if (!trimmed || trimmed.startsWith("#") || trimmed.startsWith("^")) continue;
      const parts = trimmed.split(/\s+/);
      if (parts.length === 2 && parts[1] === ref && /^[0-9a-f]{40}$/i.test(parts[0])) {
        return parts[0].toLowerCase();
      }
    }
  }
  throw new Error(`Cannot resolve ${ref} from static .git metadata; pass --source-commit <40-hex-sha>`);
}

export function resolveTimestamp(option) {
  if (option === undefined) return null;
  if (option === "now") {
    return new Date().toISOString();
  }
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(option)) {
    throw new Error("--timestamp must be an ISO-8601 timestamp with timezone or 'now'");
  }
  const parsed = new Date(option);
  if (Number.isNaN(parsed.getTime())) {
    throw new Error(`Invalid timestamp: ${option}`);
  }
  return parsed.toISOString();
}

export function assertNoMachinePathsInOutput(text, pathsToForbid) {
  if (/[A-Za-z]:\\/.test(text)) {
    throw new Error("Generated output unexpectedly contains a Windows drive path");
  }
  for (const candidate of pathsToForbid) {
    if (!candidate) continue;
    const variants = new Set([
      candidate,
      candidate.replace(/\\/g, "/"),
      JSON.stringify(candidate).slice(1, -1),
    ]);
    for (const variant of variants) {
      if (variant.length > 2 && text.includes(variant)) {
        throw new Error("Generated output unexpectedly contains an absolute machine path");
      }
    }
  }
}

export function writeOutputFile(filePath, text) {
  mkdirSync(path.dirname(filePath), { recursive: true });
  writeFileSync(filePath, text, "utf8");
}
