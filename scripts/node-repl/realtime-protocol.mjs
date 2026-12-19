// Pure Node ESM implementation of the skydive realtime protocol v0.1
// primitives shared with apps/OpenComputerUseWindows/internal/rtcore:
// UTF-8 validation, Unicode NFC, canonical JSON + action digests, action
// schema validation/normalization, and NDJSON LineBuffer semantics.
//
// No external dependencies; Node built-ins only.

import { createHmac, randomBytes } from "node:crypto";

export const DEFAULT_MAX_LINE_BYTES = 65536;
export const OCU_CODE_INVALID_PARAMS = "protocol/invalid_params";
export const OCU_CODE_GLOBAL_INPUT_DISABLED = "safety/global_input_disabled";
export const OCU_CODE_INVALID_UTF8 = "action/invalid_utf8";

export const MAX_SAFE_JSON_INTEGER = 9007199254740991;
export const MIN_SAFE_JSON_INTEGER = -9007199254740991;

// Fixed protocol v0.1 test key (docs/design-docs/skydive-realtime/13-protocol-v0.1.md §8.3).
// Test vectors only; production must use randomDigestKey().
export const TEST_DIGEST_KEY_HEX =
  "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f";

const MAX_CANONICAL_DEPTH = 64;
const MAX_STRICT_JSON_DEPTH = 64;
const MAX_ACTION_TEXT_BYTES = 102400;
const MAX_ACTION_KEY_BYTES = 128;
const MAX_ACTION_SNAPSHOT_ID_SCALARS = 128;
const MAX_WAIT_DURATION_MS = 60000;
const MAX_SCROLL_PAGES = 100;
const MAX_CLICK_COUNT = 3;

const hasOwn = (obj, key) => Object.prototype.hasOwnProperty.call(obj, key);

class JSONNumberLiteral {
  constructor(raw) {
    this.raw = raw;
  }
}

// ---------------------------------------------------------------------------
// UTF-8 / Unicode helpers
// ---------------------------------------------------------------------------

function hasLoneSurrogate(s) {
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff) {
      if (i + 1 >= s.length) return true;
      const next = s.charCodeAt(i + 1);
      if (next < 0xdc00 || next > 0xdfff) return true;
      i++;
    } else if (c >= 0xdc00 && c <= 0xdfff) {
      return true;
    }
  }
  return false;
}

// Reports whether s is valid UTF-8 / Unicode scalar text (no lone surrogates).
export function validUTF8String(s) {
  return typeof s === "string" && !hasLoneSurrogate(s);
}

// Strict UTF-8 byte decoder: rejects overlong encodings, encoded surrogates,
// code points above U+10FFFF, stray continuation bytes, and truncated scalars.
export function decodeUTF8Strict(bytes) {
  let u8;
  if (bytes instanceof Uint8Array) {
    u8 = bytes;
  } else if (Array.isArray(bytes)) {
    u8 = Uint8Array.from(bytes);
  } else {
    throw new TypeError("decodeUTF8Strict expects UTF-8 bytes");
  }
  let out = "";
  let i = 0;
  const n = u8.length;
  while (i < n) {
    const b0 = u8[i];
    let cp;
    if (b0 <= 0x7f) {
      cp = b0;
      i += 1;
    } else if (b0 >= 0xc2 && b0 <= 0xdf) {
      if (i + 1 >= n) throw new Error("invalid UTF-8");
      const b1 = u8[i + 1];
      if ((b1 & 0xc0) !== 0x80) throw new Error("invalid UTF-8");
      cp = ((b0 & 0x1f) << 6) | (b1 & 0x3f);
      i += 2;
    } else if (b0 >= 0xe0 && b0 <= 0xef) {
      if (i + 2 >= n) throw new Error("invalid UTF-8");
      const b1 = u8[i + 1];
      const b2 = u8[i + 2];
      if ((b1 & 0xc0) !== 0x80 || (b2 & 0xc0) !== 0x80) {
        throw new Error("invalid UTF-8");
      }
      if (b0 === 0xe0 && b1 < 0xa0) throw new Error("invalid UTF-8");
      if (b0 === 0xed && b1 >= 0xa0) throw new Error("invalid UTF-8");
      cp = ((b0 & 0x0f) << 12) | ((b1 & 0x3f) << 6) | (b2 & 0x3f);
      i += 3;
    } else if (b0 >= 0xf0 && b0 <= 0xf4) {
      if (i + 3 >= n) throw new Error("invalid UTF-8");
      const b1 = u8[i + 1];
      const b2 = u8[i + 2];
      const b3 = u8[i + 3];
      if ((b1 & 0xc0) !== 0x80 || (b2 & 0xc0) !== 0x80 || (b3 & 0xc0) !== 0x80) {
        throw new Error("invalid UTF-8");
      }
      if (b0 === 0xf0 && b1 < 0x90) throw new Error("invalid UTF-8");
      if (b0 === 0xf4 && b1 > 0x8f) throw new Error("invalid UTF-8");
      cp =
        ((b0 & 0x07) << 18) |
        ((b1 & 0x3f) << 12) |
        ((b2 & 0x3f) << 6) |
        (b3 & 0x3f);
      i += 4;
    } else {
      throw new Error("invalid UTF-8");
    }
    out += String.fromCodePoint(cp);
  }
  return out;
}

export function normalizeNFC(s) {
  if (typeof s !== "string") {
    throw new TypeError("normalizeNFC expects a string");
  }
  return s.normalize("NFC");
}

// Number of Unicode scalar values, matching Go's utf8.RuneCountInString for
// valid scalar text.
export function scalarLen(s) {
  if (typeof s !== "string") {
    throw new TypeError("scalarLen expects a string");
  }
  let count = 0;
  for (const _ of s) count++;
  return count;
}

// ---------------------------------------------------------------------------
// Canonical JSON and action digest
// ---------------------------------------------------------------------------

function compareUTF8(a, b) {
  return Buffer.compare(Buffer.from(a, "utf8"), Buffer.from(b, "utf8"));
}

function appendCanonicalString(parts, s, normalize) {
  if (!validUTF8String(s)) {
    throw new Error("canonical JSON: string is not valid UTF-8");
  }
  if (normalize) {
    s = normalizeNFC(s);
    if (!validUTF8String(s)) {
      throw new Error("canonical JSON: normalized string is not valid UTF-8");
    }
  }
  let out = '"';
  for (const ch of s) {
    const cp = ch.codePointAt(0);
    switch (cp) {
      case 0x22:
        out += '\\"';
        break;
      case 0x5c:
        out += "\\\\";
        break;
      case 0x08:
        out += "\\b";
        break;
      case 0x0c:
        out += "\\f";
        break;
      case 0x0a:
        out += "\\n";
        break;
      case 0x0d:
        out += "\\r";
        break;
      case 0x09:
        out += "\\t";
        break;
      default:
        if (cp < 0x20) {
          out += "\\u00" + cp.toString(16).padStart(2, "0");
        } else {
          out += ch;
        }
    }
  }
  parts.push(out, '"');
}

function appendCanonicalNumber(parts, value) {
  if (typeof value === "bigint") {
    if (
      value < BigInt(MIN_SAFE_JSON_INTEGER) ||
      value > BigInt(MAX_SAFE_JSON_INTEGER)
    ) {
      throw new Error("canonical JSON: integer out of safe range");
    }
    parts.push(value.toString(10));
    return;
  }
  if (!Number.isFinite(value) || !Number.isInteger(value)) {
    throw new Error("canonical JSON: floating point values are not allowed");
  }
  if (!Number.isSafeInteger(value)) {
    throw new Error("canonical JSON: integer out of safe range");
  }
  if (value === 0) {
    parts.push("0");
    return;
  }
  parts.push(String(value));
}

function appendCanonicalJSONNumberLiteral(parts, raw) {
  if (raw === "") {
    throw new Error("canonical JSON: empty number");
  }
  let digits = raw;
  if (digits[0] === "-") digits = digits.slice(1);
  if (digits === "") {
    throw new Error("canonical JSON: invalid number");
  }
  for (let i = 0; i < digits.length; i++) {
    const c = digits.charCodeAt(i);
    if (c < 0x30 || c > 0x39) {
      throw new Error("canonical JSON: only safe integers are allowed");
    }
  }
  if (digits.length > 1 && digits[0] === "0") {
    throw new Error("canonical JSON: leading zero in number");
  }
  let value;
  try {
    value = BigInt(raw);
  } catch {
    throw new Error("canonical JSON: integer out of safe range");
  }
  if (
    value < BigInt(MIN_SAFE_JSON_INTEGER) ||
    value > BigInt(MAX_SAFE_JSON_INTEGER)
  ) {
    throw new Error("canonical JSON: integer out of safe range");
  }
  parts.push(value === 0n ? "0" : value.toString(10));
}

function appendCanonical(parts, value, depth) {
  if (depth > MAX_CANONICAL_DEPTH) {
    throw new Error("canonical JSON: nesting depth exceeds 64");
  }
  if (value === null) {
    parts.push("null");
    return;
  }
  switch (typeof value) {
    case "boolean":
      parts.push(value ? "true" : "false");
      return;
    case "string":
      appendCanonicalString(parts, value, true);
      return;
    case "number":
    case "bigint":
      appendCanonicalNumber(parts, value);
      return;
    case "object":
      break;
    default:
      throw new Error(`canonical JSON: unsupported value type ${typeof value}`);
  }
  if (value instanceof JSONNumberLiteral) {
    appendCanonicalJSONNumberLiteral(parts, value.raw);
    return;
  }
  if (Array.isArray(value)) {
    parts.push("[");
    for (let i = 0; i < value.length; i++) {
      if (i > 0) parts.push(",");
      appendCanonical(parts, value[i], depth + 1);
    }
    parts.push("]");
    return;
  }
  const proto = Object.getPrototypeOf(value);
  if (proto !== Object.prototype && proto !== null) {
    throw new Error("canonical JSON: unsupported object type");
  }
  const keys = Object.keys(value);
  for (const key of keys) {
    if (!validUTF8String(key)) {
      throw new Error("canonical JSON: object key is not valid UTF-8");
    }
  }
  keys.sort(compareUTF8);
  parts.push("{");
  for (let i = 0; i < keys.length; i++) {
    if (i > 0) parts.push(",");
    const key = keys[i];
    // Object keys are sorted and emitted as-is (no NFC normalization).
    appendCanonicalString(parts, key, false);
    parts.push(":");
    appendCanonical(parts, value[key], depth + 1);
  }
  parts.push("}");
}

// Canonical JSON bytes per protocol v0.1 §8.3. Returns a UTF-8 Buffer.
export function canonicalJSON(value) {
  const parts = [];
  appendCanonical(parts, value, 0);
  return Buffer.from(parts.join(""), "utf8");
}

function rectCanonicalValue(r) {
  return { x: r.x, y: r.y, width: r.width, height: r.height };
}

function targetIdentityCanonicalValue(identity) {
  if (identity === null || typeof identity !== "object") {
    throw new Error("canonical JSON: invalid target identity");
  }
  const kind = identity.kind;
  if (kind !== "element" && kind !== "windowPoint") {
    throw new Error(
      `canonical JSON: unsupported target identity kind ${JSON.stringify(kind)}`
    );
  }
  const out = {
    kind,
    windowId: identity.windowId,
    pid: identity.pid,
    windowBounds: rectCanonicalValue(identity.windowBounds),
  };
  if (kind === "element") {
    const el = identity.element;
    if (el === null || el === undefined || typeof el !== "object") {
      throw new Error(
        "canonical JSON: element target identity is missing element"
      );
    }
    const runtimeId = Array.isArray(el.runtimeId) ? el.runtimeId.slice() : [];
    const element = {
      index: el.index,
      runtimeId,
      controlType: el.controlType,
      automationId: el.automationId,
      nameDigest: el.nameDigest,
      frame: rectCanonicalValue(el.frame),
    };
    if (el.windowHandle !== undefined && el.windowHandle !== null) {
      element.windowHandle = el.windowHandle;
    }
    out.element = element;
  }
  return out;
}

// Canonical JSON bytes for the action digest input object.
export function actionDigestCanonicalJSON(input) {
  if (input === null || typeof input !== "object") {
    throw new Error("action digest input must be an object");
  }
  const targetIdentity = targetIdentityCanonicalValue(input.targetIdentity);
  const obj = {
    actionId: input.actionId,
    actionSeq: input.actionSeq,
    epoch: input.epoch,
    geometryRevision: input.geometryRevision,
    normalizedParams: input.normalizedParams,
    normalizedTarget: input.normalizedTarget,
    observationRevision: input.observationRevision,
    sessionId: input.sessionId,
    snapshotId: input.snapshotId,
    targetIdentity,
    type: input.type,
  };
  return canonicalJSON(obj);
}

export function fixedTestDigestKey() {
  return Buffer.from(TEST_DIGEST_KEY_HEX, "hex");
}

export function randomDigestKey() {
  return randomBytes(32);
}

// Returns "hmac-sha256:" + lowercase hex HMAC-SHA256(key, canonical bytes).
export function computeActionDigest(key, input) {
  const keyBytes =
    typeof key === "string" ? Buffer.from(key, "utf8") : Buffer.from(key);
  const canonical = actionDigestCanonicalJSON(input);
  const mac = createHmac("sha256", keyBytes).update(canonical).digest("hex");
  return "hmac-sha256:" + mac;
}

// ---------------------------------------------------------------------------
// Strict JSON object decoding
// ---------------------------------------------------------------------------

function isJSONWhitespaceCode(c) {
  return c === 0x20 || c === 0x09 || c === 0x0a || c === 0x0d;
}

function parseJSONHex4(text, start) {
  if (start + 4 > text.length) {
    throw new Error("short unicode escape in string");
  }
  let value = 0;
  for (let i = 0; i < 4; i++) {
    const c = text.charCodeAt(start + i);
    let digit;
    if (c >= 0x30 && c <= 0x39) {
      digit = c - 0x30;
    } else if (c >= 0x61 && c <= 0x66) {
      digit = c - 0x61 + 10;
    } else if (c >= 0x41 && c <= 0x46) {
      digit = c - 0x41 + 10;
    } else {
      throw new Error("invalid unicode escape in string");
    }
    value = (value << 4) | digit;
  }
  return { value, next: start + 4 };
}

class StrictJSONParser {
  constructor(text) {
    this.text = text;
    this.i = 0;
  }

  skipWs() {
    const t = this.text;
    while (this.i < t.length && isJSONWhitespaceCode(t.charCodeAt(this.i))) {
      this.i++;
    }
  }

  parseValue(depth) {
    if (depth > MAX_STRICT_JSON_DEPTH) {
      throw new Error("JSON nesting is too deep");
    }
    this.skipWs();
    if (this.i >= this.text.length) {
      throw new Error("malformed JSON");
    }
    const c = this.text[this.i];
    switch (c) {
      case "{":
        return this.parseObject(depth);
      case "[":
        return this.parseArray(depth);
      case '"':
        return this.parseString();
      case "t":
        return this.parseLiteral("true", true);
      case "f":
        return this.parseLiteral("false", false);
      case "n":
        return this.parseLiteral("null", null);
      default:
        if (c === "-" || (c >= "0" && c <= "9")) {
          return this.parseNumber();
        }
        throw new Error("malformed JSON");
    }
  }

  parseLiteral(lit, value) {
    if (this.text.slice(this.i, this.i + lit.length) !== lit) {
      throw new Error("malformed JSON");
    }
    this.i += lit.length;
    return value;
  }

  parseObject(depth) {
    this.i++; // {
    const obj = Object.create(null);
    const seen = new Set();
    this.skipWs();
    if (this.text[this.i] === "}") {
      this.i++;
      return obj;
    }
    for (;;) {
      this.skipWs();
      if (this.i >= this.text.length || this.text[this.i] !== '"') {
        throw new Error("malformed JSON object key");
      }
      const key = this.parseString();
      if (seen.has(key)) {
        throw new Error("duplicate JSON object key");
      }
      seen.add(key);
      this.skipWs();
      if (this.text[this.i] !== ":") {
        throw new Error("malformed JSON object");
      }
      this.i++;
      obj[key] = this.parseValue(depth + 1);
      this.skipWs();
      const c = this.text[this.i];
      if (c === ",") {
        this.i++;
        continue;
      }
      if (c === "}") {
        this.i++;
        return obj;
      }
      throw new Error("malformed JSON object");
    }
  }

  parseArray(depth) {
    this.i++; // [
    const arr = [];
    this.skipWs();
    if (this.text[this.i] === "]") {
      this.i++;
      return arr;
    }
    for (;;) {
      arr.push(this.parseValue(depth + 1));
      this.skipWs();
      const c = this.text[this.i];
      if (c === ",") {
        this.i++;
        continue;
      }
      if (c === "]") {
        this.i++;
        return arr;
      }
      throw new Error("malformed JSON array");
    }
  }

  parseString() {
    const t = this.text;
    this.i++; // opening quote
    let out = "";
    while (this.i < t.length) {
      const code = t.charCodeAt(this.i);
      if (code === 0x22) {
        this.i++;
        return out;
      }
      if (code < 0x20) {
        throw new Error("unescaped C0 control character in string");
      }
      if (code !== 0x5c) {
        out += t[this.i];
        this.i++;
        continue;
      }
      this.i++; // backslash
      if (this.i >= t.length) {
        throw new Error("unterminated escape in string");
      }
      const esc = t[this.i++];
      switch (esc) {
        case '"':
          out += '"';
          break;
        case "\\":
          out += "\\";
          break;
        case "/":
          out += "/";
          break;
        case "b":
          out += "\b";
          break;
        case "f":
          out += "\f";
          break;
        case "n":
          out += "\n";
          break;
        case "r":
          out += "\r";
          break;
        case "t":
          out += "\t";
          break;
        case "u": {
          const res = parseJSONHex4(t, this.i);
          this.i = res.next;
          if (res.value >= 0xd800 && res.value <= 0xdbff) {
            if (this.i + 2 > t.length || t[this.i] !== "\\" || t[this.i + 1] !== "u") {
              throw new Error("unpaired high surrogate in string");
            }
            const low = parseJSONHex4(t, this.i + 2);
            this.i = low.next;
            if (low.value < 0xdc00 || low.value > 0xdfff) {
              throw new Error("unpaired high surrogate in string");
            }
            const cp =
              0x10000 +
              ((res.value - 0xd800) << 10) +
              (low.value - 0xdc00);
            out += String.fromCodePoint(cp);
          } else if (res.value >= 0xdc00 && res.value <= 0xdfff) {
            throw new Error("unpaired low surrogate in string");
          } else {
            out += String.fromCharCode(res.value);
          }
          break;
        }
        default:
          throw new Error("invalid escape in string");
      }
    }
    throw new Error("unterminated string");
  }

  parseNumber() {
    const t = this.text;
    const start = this.i;
    if (t[this.i] === "-") this.i++;
    if (this.i >= t.length) throw new Error("malformed JSON");
    if (t[this.i] === "0") {
      this.i++;
    } else if (t[this.i] >= "1" && t[this.i] <= "9") {
      this.i++;
      while (this.i < t.length && t[this.i] >= "0" && t[this.i] <= "9") {
        this.i++;
      }
    } else {
      throw new Error("malformed JSON");
    }
    if (this.i < t.length && t[this.i] === ".") {
      this.i++;
      if (this.i >= t.length || t[this.i] < "0" || t[this.i] > "9") {
        throw new Error("malformed JSON");
      }
      while (this.i < t.length && t[this.i] >= "0" && t[this.i] <= "9") {
        this.i++;
      }
    }
    if (this.i < t.length && (t[this.i] === "e" || t[this.i] === "E")) {
      this.i++;
      if (this.i < t.length && (t[this.i] === "+" || t[this.i] === "-")) {
        this.i++;
      }
      if (this.i >= t.length || t[this.i] < "0" || t[this.i] > "9") {
        throw new Error("malformed JSON");
      }
      while (this.i < t.length && t[this.i] >= "0" && t[this.i] <= "9") {
        this.i++;
      }
    }
    return new JSONNumberLiteral(t.slice(start, this.i));
  }
}

function parseStrictJSONObject(text) {
  let start = 0;
  let end = text.length;
  while (start < end && isJSONWhitespaceCode(text.charCodeAt(start))) start++;
  while (end > start && isJSONWhitespaceCode(text.charCodeAt(end - 1))) end--;
  const trimmed = text.slice(start, end);
  if (trimmed.length === 0 || trimmed[0] !== "{") {
    throw new Error("expected a single JSON object");
  }
  const parser = new StrictJSONParser(trimmed);
  const value = parser.parseValue(0);
  parser.skipWs();
  if (parser.i !== trimmed.length) {
    throw new Error("trailing content after JSON object");
  }
  if (
    value === null ||
    typeof value !== "object" ||
    Array.isArray(value) ||
    value instanceof JSONNumberLiteral
  ) {
    throw new Error("expected a single JSON object");
  }
  return value;
}

function strictJSONObjectFromRaw(raw) {
  let text;
  if (raw instanceof Uint8Array) {
    if (
      raw.length >= 3 &&
      raw[0] === 0xef &&
      raw[1] === 0xbb &&
      raw[2] === 0xbf
    ) {
      throw new Error("UTF-8 BOM is not allowed");
    }
    try {
      text = decodeUTF8Strict(raw);
    } catch {
      throw new Error("invalid UTF-8");
    }
  } else if (typeof raw === "string") {
    if (raw.startsWith("\uFEFF")) {
      throw new Error("UTF-8 BOM is not allowed");
    }
    if (!validUTF8String(raw)) {
      throw new Error("invalid UTF-8");
    }
    text = raw;
  } else {
    throw new Error("expected UTF-8 bytes or string");
  }
  return parseStrictJSONObject(text);
}

// ---------------------------------------------------------------------------
// Action schema validation and normalization
// ---------------------------------------------------------------------------

export class ActionParseError extends Error {
  constructor(ocuCode, field, reason) {
    const message =
      field === ""
        ? `${ocuCode}: ${reason}`
        : `${ocuCode}: field ${field}: ${reason}`;
    super(message);
    this.name = "ActionParseError";
    this.ocuCode = ocuCode;
    this.field = field;
    this.reason = reason;
  }
}

function invalidAction(field, reason) {
  return new ActionParseError(OCU_CODE_INVALID_PARAMS, field, reason);
}

function joinField(prefix, name) {
  return prefix === "" ? name : `${prefix}.${name}`;
}

function isJSONObject(value) {
  return (
    value !== null &&
    typeof value === "object" &&
    !Array.isArray(value) &&
    !(value instanceof JSONNumberLiteral)
  );
}

const GLOBAL_METHOD_FIELD_NAMES = new Set([
  "method",
  "keyMethod",
  "clickMethod",
  "click_method",
  "key_method",
]);

function isGoSpaceCode(c) {
  return (
    c === 0x09 ||
    c === 0x0a ||
    c === 0x0b ||
    c === 0x0c ||
    c === 0x0d ||
    c === 0x20 ||
    c === 0x85 ||
    c === 0xa0 ||
    c === 0x1680 ||
    (c >= 0x2000 && c <= 0x200a) ||
    c === 0x2028 ||
    c === 0x2029 ||
    c === 0x202f ||
    c === 0x205f ||
    c === 0x3000
  );
}

function goTrimSpace(s) {
  let start = 0;
  let end = s.length;
  while (start < end && isGoSpaceCode(s.charCodeAt(start))) start++;
  while (end > start && isGoSpaceCode(s.charCodeAt(end - 1))) end--;
  return s.slice(start, end);
}

function isGlobalMethodValue(s) {
  return typeof s === "string" && goTrimSpace(s).toLowerCase() === "global";
}

function findGlobalMethodField(value, path) {
  if (Array.isArray(value)) {
    for (let i = 0; i < value.length; i++) {
      const found = findGlobalMethodField(value[i], `${path}[${i}]`);
      if (found !== null) return found;
    }
    return null;
  }
  if (isJSONObject(value)) {
    const keys = Object.keys(value).sort(compareUTF8);
    for (const key of keys) {
      const fieldPath = joinField(path, key);
      if (GLOBAL_METHOD_FIELD_NAMES.has(key) && typeof value[key] === "string") {
        if (isGlobalMethodValue(value[key])) {
          return { field: fieldPath };
        }
      }
      const found = findGlobalMethodField(value[key], fieldPath);
      if (found !== null) return found;
    }
  }
  return null;
}

function checkAllowedKeys(m, allowed, prefix) {
  const keys = Object.keys(m).sort(compareUTF8);
  for (const key of keys) {
    if (!allowed.has(key)) {
      throw invalidAction(joinField(prefix, key), "unexpected_field");
    }
  }
}

function isJSONIntegerLiteral(s) {
  if (s === "") return false;
  let digits = s;
  if (digits[0] === "-") digits = digits.slice(1);
  if (digits === "") return false;
  for (let i = 0; i < digits.length; i++) {
    const c = digits.charCodeAt(i);
    if (c < 0x30 || c > 0x39) return false;
  }
  if (digits.length > 1 && digits[0] === "0") return false;
  return true;
}

function parseActionInteger(value, field, min, max) {
  if (!(value instanceof JSONNumberLiteral)) {
    throw invalidAction(field, "expected_integer");
  }
  const literal = value.raw;
  if (!isJSONIntegerLiteral(literal)) {
    throw invalidAction(field, "expected_integer");
  }
  let parsed;
  try {
    parsed = BigInt(literal);
  } catch {
    throw invalidAction(field, "out_of_range");
  }
  if (parsed < BigInt(min) || parsed > BigInt(max)) {
    throw invalidAction(field, "out_of_range");
  }
  return Number(parsed);
}

function parseSnapshotID(m) {
  if (!hasOwn(m, "snapshotId")) {
    throw invalidAction("target.snapshotId", "missing_field");
  }
  const raw = m.snapshotId;
  if (typeof raw !== "string") {
    throw invalidAction("target.snapshotId", "expected_string");
  }
  if (raw === "") {
    throw invalidAction("target.snapshotId", "empty");
  }
  if (scalarLen(raw) > MAX_ACTION_SNAPSHOT_ID_SCALARS) {
    throw invalidAction("target.snapshotId", "too_long");
  }
  return raw;
}

function parseActionTarget(value) {
  if (!isJSONObject(value)) {
    throw invalidAction("target", "expected_object");
  }
  if (!hasOwn(value, "kind")) {
    throw invalidAction("target.kind", "missing_field");
  }
  const rawKind = value.kind;
  if (typeof rawKind !== "string") {
    throw invalidAction("target.kind", "expected_string");
  }
  switch (rawKind) {
    case "element": {
      checkAllowedKeys(
        value,
        new Set(["kind", "snapshotId", "elementIndex"]),
        "target"
      );
      const snapshotId = parseSnapshotID(value);
      if (!hasOwn(value, "elementIndex")) {
        throw invalidAction("target.elementIndex", "missing_field");
      }
      const elementIndex = parseActionInteger(
        value.elementIndex,
        "target.elementIndex",
        0,
        MAX_SAFE_JSON_INTEGER
      );
      return {
        kind: "element",
        normalized: { kind: "element", snapshotId, elementIndex },
      };
    }
    case "windowPoint": {
      checkAllowedKeys(
        value,
        new Set(["kind", "snapshotId", "x", "y"]),
        "target"
      );
      const snapshotId = parseSnapshotID(value);
      if (!hasOwn(value, "x")) {
        throw invalidAction("target.x", "missing_field");
      }
      const x = parseActionInteger(
        value.x,
        "target.x",
        0,
        MAX_SAFE_JSON_INTEGER
      );
      if (!hasOwn(value, "y")) {
        throw invalidAction("target.y", "missing_field");
      }
      const y = parseActionInteger(
        value.y,
        "target.y",
        0,
        MAX_SAFE_JSON_INTEGER
      );
      return {
        kind: "windowPoint",
        normalized: { kind: "windowPoint", snapshotId, x, y },
      };
    }
    default:
      throw invalidAction("target.kind", "unsupported_kind");
  }
}

function parseActionParams(actionType, value, targetKind) {
  if (!isJSONObject(value)) {
    throw invalidAction("params", "expected_object");
  }
  switch (actionType) {
    case "click": {
      checkAllowedKeys(
        value,
        new Set(["method", "button", "clickCount"]),
        "params"
      );
      let method = "auto";
      if (hasOwn(value, "method")) {
        const rawMethod = value.method;
        if (typeof rawMethod !== "string") {
          throw invalidAction("params.method", "expected_string");
        }
        switch (rawMethod) {
          case "auto":
          case "accessibility":
          case "app_post":
            method = rawMethod;
            break;
          default:
            throw invalidAction("params.method", "unsupported_value");
        }
      }
      if (method === "accessibility" && targetKind !== "element") {
        throw invalidAction("params.method", "method_requires_element_target");
      }
      let button = "left";
      if (hasOwn(value, "button")) {
        const rawButton = value.button;
        if (typeof rawButton !== "string") {
          throw invalidAction("params.button", "expected_string");
        }
        switch (rawButton) {
          case "left":
          case "right":
          case "middle":
            button = rawButton;
            break;
          default:
            throw invalidAction("params.button", "unsupported_value");
        }
      }
      let clickCount = 1;
      if (hasOwn(value, "clickCount")) {
        clickCount = parseActionInteger(
          value.clickCount,
          "params.clickCount",
          1,
          MAX_CLICK_COUNT
        );
      }
      return { method, button, clickCount };
    }

    case "type_text": {
      checkAllowedKeys(value, new Set(["method", "text"]), "params");
      let method = "auto";
      if (hasOwn(value, "method")) {
        const rawMethod = value.method;
        if (typeof rawMethod !== "string") {
          throw invalidAction("params.method", "expected_string");
        }
        if (rawMethod !== "auto") {
          throw invalidAction("params.method", "unsupported_value");
        }
        method = rawMethod;
      }
      if (!hasOwn(value, "text")) {
        throw invalidAction("params.text", "missing_field");
      }
      if (typeof value.text !== "string") {
        throw invalidAction("params.text", "expected_string");
      }
      let text = normalizeNFC(value.text);
      if (Buffer.byteLength(text, "utf8") < 1) {
        throw invalidAction("params.text", "text_length");
      }
      if (Buffer.byteLength(text, "utf8") > MAX_ACTION_TEXT_BYTES) {
        throw invalidAction("params.text", "text_too_long");
      }
      return { method, text };
    }

    case "press_key": {
      checkAllowedKeys(value, new Set(["method", "key"]), "params");
      let method = "auto";
      if (hasOwn(value, "method")) {
        const rawMethod = value.method;
        if (typeof rawMethod !== "string") {
          throw invalidAction("params.method", "expected_string");
        }
        if (rawMethod !== "auto") {
          throw invalidAction("params.method", "unsupported_value");
        }
        method = rawMethod;
      }
      if (!hasOwn(value, "key")) {
        throw invalidAction("params.key", "missing_field");
      }
      if (typeof value.key !== "string") {
        throw invalidAction("params.key", "expected_string");
      }
      let key = normalizeNFC(value.key);
      if (Buffer.byteLength(key, "utf8") < 1) {
        throw invalidAction("params.key", "key_length");
      }
      if (Buffer.byteLength(key, "utf8") > MAX_ACTION_KEY_BYTES) {
        throw invalidAction("params.key", "key_too_long");
      }
      return { method, key };
    }

    case "set_value": {
      checkAllowedKeys(value, new Set(["value"]), "params");
      if (!hasOwn(value, "value")) {
        throw invalidAction("params.value", "missing_field");
      }
      if (typeof value.value !== "string") {
        throw invalidAction("params.value", "expected_string");
      }
      let val = normalizeNFC(value.value);
      if (Buffer.byteLength(val, "utf8") > MAX_ACTION_TEXT_BYTES) {
        throw invalidAction("params.value", "value_too_long");
      }
      return { value: val };
    }

    case "scroll": {
      checkAllowedKeys(value, new Set(["direction", "pages"]), "params");
      if (!hasOwn(value, "direction")) {
        throw invalidAction("params.direction", "missing_field");
      }
      if (typeof value.direction !== "string") {
        throw invalidAction("params.direction", "expected_string");
      }
      const direction = value.direction;
      switch (direction) {
        case "up":
        case "down":
        case "left":
        case "right":
          break;
        default:
          throw invalidAction("params.direction", "unsupported_value");
      }
      let pages = 1;
      if (hasOwn(value, "pages")) {
        pages = parseActionInteger(value.pages, "params.pages", 1, MAX_SCROLL_PAGES);
      }
      return { direction, pages };
    }

    case "wait": {
      checkAllowedKeys(value, new Set(["durationMs"]), "params");
      if (!hasOwn(value, "durationMs")) {
        throw invalidAction("params.durationMs", "missing_field");
      }
      const durationMs = parseActionInteger(
        value.durationMs,
        "params.durationMs",
        0,
        MAX_WAIT_DURATION_MS
      );
      return { durationMs };
    }
  }
  throw invalidAction("type", "unsupported_type");
}

// Parses and validates one action JSON object line per protocol v0.1 §6.2.
// raw must be one JSON object (UTF-8 bytes or a JS string). Throws
// ActionParseError with .ocuCode/.field/.reason on failure.
export function parseActionObject(raw) {
  let obj;
  try {
    obj = strictJSONObjectFromRaw(raw);
  } catch (err) {
    throw invalidAction("", err && err.message ? err.message : "malformed JSON");
  }
  const globalField = findGlobalMethodField(obj, "");
  if (globalField !== null) {
    throw new ActionParseError(
      OCU_CODE_GLOBAL_INPUT_DISABLED,
      globalField.field,
      "global_input_disabled"
    );
  }

  checkAllowedKeys(obj, new Set(["type", "target", "params"]), "");

  if (!hasOwn(obj, "type")) {
    throw invalidAction("type", "missing_field");
  }
  if (typeof obj.type !== "string") {
    throw invalidAction("type", "expected_string");
  }
  const actionType = obj.type;
  switch (actionType) {
    case "click":
    case "type_text":
    case "press_key":
    case "set_value":
    case "scroll":
    case "wait":
      break;
    default:
      throw invalidAction("type", "unsupported_type");
  }

  let normalizedTarget = null;
  let targetKind = "";
  if (actionType === "wait") {
    if (hasOwn(obj, "target")) {
      throw invalidAction("target", "target_not_allowed");
    }
  } else {
    if (!hasOwn(obj, "target")) {
      throw invalidAction("target", "missing_field");
    }
    const parsedTarget = parseActionTarget(obj.target);
    normalizedTarget = parsedTarget.normalized;
    targetKind = parsedTarget.kind;
    if (actionType !== "click" && targetKind !== "element") {
      throw invalidAction("target.kind", "unsupported_target_kind");
    }
  }

  if (!hasOwn(obj, "params")) {
    throw invalidAction("params", "missing_field");
  }
  const normalizedParams = parseActionParams(actionType, obj.params, targetKind);

  const canonicalAction = { type: actionType, params: normalizedParams };
  if (normalizedTarget !== null) {
    canonicalAction.target = normalizedTarget;
  }
  return {
    type: actionType,
    target: normalizedTarget,
    params: normalizedParams,
    canonicalAction,
  };
}

// ---------------------------------------------------------------------------
// NDJSON LineBuffer
// ---------------------------------------------------------------------------

export class InvalidUTF8Error extends Error {
  constructor() {
    super(`${OCU_CODE_INVALID_UTF8}: delta is not a valid UTF-8 string`);
    this.name = "InvalidUTF8Error";
    this.ocuCode = OCU_CODE_INVALID_UTF8;
  }
}

function isBlankLine(line) {
  for (let i = 0; i < line.length; i++) {
    const c = line.charCodeAt(i);
    if (c !== 0x20 && c !== 0x09 && c !== 0x0d) return false;
  }
  return true;
}

export class LineBuffer {
  constructor(maxBytes = 0) {
    this.maxBytes = maxBytes <= 0 ? DEFAULT_MAX_LINE_BYTES : maxBytes;
    this._pending = Buffer.alloc(0);
    this._overflowed = false;
  }

  get overflowed() {
    return this._overflowed;
  }

  // Accepts a JS string (valid Unicode scalar text) or UTF-8 bytes
  // (Uint8Array/Buffer, e.g. decoded from bytesHex vector input).
  // Returns { lines, overflow, error }. Invalid UTF-8 yields
  // error.ocuCode === "action/invalid_utf8" and leaves the buffer unchanged.
  append(delta) {
    let bytes;
    if (typeof delta === "string") {
      if (!validUTF8String(delta)) {
        return { lines: [], overflow: false, error: new InvalidUTF8Error() };
      }
      bytes = Buffer.from(delta, "utf8");
    } else if (delta instanceof Uint8Array) {
      try {
        decodeUTF8Strict(delta);
      } catch {
        return { lines: [], overflow: false, error: new InvalidUTF8Error() };
      }
      bytes = Buffer.from(delta);
    } else {
      throw new TypeError("LineBuffer.append expects a string or UTF-8 bytes");
    }

    if (this.maxBytes <= 0) {
      this.maxBytes = DEFAULT_MAX_LINE_BYTES;
    }
    if (this._overflowed) {
      return { lines: [], overflow: true, error: null };
    }

    this._pending =
      this._pending.length === 0
        ? bytes
        : Buffer.concat([this._pending, bytes]);

    const lines = [];
    for (;;) {
      const index = this._pending.indexOf(0x0a);
      if (index < 0) break;
      const rawLen = index + 1;
      if (rawLen > this.maxBytes) {
        this._pending = Buffer.alloc(0);
        this._overflowed = true;
        return { lines, overflow: true, error: null };
      }
      let line = decodeUTF8Strict(this._pending.subarray(0, index));
      this._pending = this._pending.subarray(rawLen);
      if (line.endsWith("\r")) {
        line = line.slice(0, -1);
      }
      if (isBlankLine(line)) continue;
      lines.push(line);
    }
    if (this._pending.length > this.maxBytes) {
      this._pending = Buffer.alloc(0);
      this._overflowed = true;
      return { lines, overflow: true, error: null };
    }
    if (this._pending.length === 0) {
      this._pending = Buffer.alloc(0);
    }
    return { lines, overflow: false, error: null };
  }

  hasNonBlankRemainder() {
    return !isBlankLine(decodeUTF8Strict(this._pending));
  }

  takeRemainder() {
    const remainder = decodeUTF8Strict(this._pending);
    this._pending = Buffer.alloc(0);
    return remainder;
  }
}
