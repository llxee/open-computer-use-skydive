import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  ActionParseError,
  LineBuffer,
  TEST_DIGEST_KEY_HEX,
  actionDigestCanonicalJSON,
  computeActionDigest,
  fixedTestDigestKey,
  parseActionObject,
} from "./realtime-protocol.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const vectorDir = path.resolve(
  here,
  "../../apps/OpenComputerUseWindows/testdata/realtime"
);

function readVector(name) {
  return JSON.parse(fs.readFileSync(path.join(vectorDir, name), "utf8"));
}

test("canonical-digest.json shared vectors", () => {
  const vector = readVector("canonical-digest.json");
  assert.equal(vector.version, "0.1");
  assert.ok(vector.cases.length >= 2);
  const key = fixedTestDigestKey();
  assert.equal(key.length, 32);
  assert.equal(key.toString("hex"), TEST_DIGEST_KEY_HEX);

  for (const tc of vector.cases) {
    assert.equal(tc.kind, "canonical_digest", tc.id);
    const bytes = actionDigestCanonicalJSON(tc.input);
    assert.equal(
      bytes.length,
      tc.expected.canonicalBytesLength,
      `${tc.id}: canonical bytes length`
    );
    const sha = createHash("sha256").update(bytes).digest("hex");
    assert.equal(sha, tc.expected.canonicalSha256, `${tc.id}: canonical sha256`);
    const digest = computeActionDigest(key, tc.input);
    assert.equal(
      digest,
      "hmac-sha256:" + tc.expected.hmacSha256,
      `${tc.id}: action digest`
    );
  }
});

test("action-schema.json shared vectors", () => {
  const vector = readVector("action-schema.json");
  assert.equal(vector.version, "0.1");
  assert.ok(vector.cases.length > 0);

  for (const tc of vector.cases) {
    assert.equal(tc.kind, "action_schema", tc.id);
    let parsed;
    let error;
    try {
      parsed = parseActionObject(tc.input.raw);
    } catch (err) {
      error = err;
    }

    if (tc.expected.ok) {
      assert.equal(
        error,
        undefined,
        `${tc.id}: unexpected parse error: ${error && error.message}`
      );
      assert.ok(parsed, `${tc.id}: expected parsed action`);
      if (tc.expected.type !== undefined) {
        assert.equal(parsed.type, tc.expected.type, `${tc.id}: type`);
      }
      if (tc.expected.normalized !== undefined) {
        assert.deepStrictEqual(
          parsed.canonicalAction,
          tc.expected.normalized,
          `${tc.id}: normalized action`
        );
      }
      continue;
    }

    assert.ok(
      error instanceof ActionParseError,
      `${tc.id}: expected ActionParseError, got ${error}`
    );
    assert.equal(
      error.ocuCode,
      tc.expected.ocuCode,
      `${tc.id}: ocuCode (${error.message})`
    );
    if (tc.expected.field !== undefined) {
      assert.equal(error.field, tc.expected.field, `${tc.id}: field`);
    }
    if (tc.input.raw.includes("SECRET_")) {
      assert.ok(
        !String(error.message).includes("SECRET_") &&
          !String(error.reason).includes("SECRET_"),
        `${tc.id}: error must not echo sensitive action content: ${error.message}`
      );
    }
  }
});

test("stream-lines.json shared vectors", () => {
  const vector = readVector("stream-lines.json");
  assert.equal(vector.version, "0.1");
  assert.ok(vector.cases.length > 0);

  for (const tc of vector.cases) {
    assert.equal(tc.kind, "stream_lines", tc.id);
    const buf = new LineBuffer(tc.input.maxBytes ?? 0);
    const gotLines = [];
    const overflowSteps = [];
    const errors = [];

    tc.input.steps.forEach((step, i) => {
      let delta;
      if (Object.prototype.hasOwnProperty.call(step, "bytesHex")) {
        delta = Buffer.from(step.bytesHex, "hex");
      } else if (Object.prototype.hasOwnProperty.call(step, "delta")) {
        delta = step.delta;
      } else {
        assert.fail(`${tc.id}: step ${i} missing delta/bytesHex`);
      }
      const res = buf.append(delta);
      gotLines.push(...res.lines);
      if (res.overflow) overflowSteps.push(i);
      if (res.error) {
        assert.equal(
          res.error.ocuCode,
          "action/invalid_utf8",
          `${tc.id}: step ${i} error ocuCode`
        );
        errors.push({ step: i, ocuCode: res.error.ocuCode });
      }
    });

    assert.deepStrictEqual(gotLines, tc.expected.lines, `${tc.id}: lines`);
    assert.deepStrictEqual(
      overflowSteps,
      tc.expected.overflowSteps,
      `${tc.id}: overflow steps`
    );
    assert.deepStrictEqual(errors, tc.expected.errors, `${tc.id}: errors`);
    assert.equal(
      buf.hasNonBlankRemainder(),
      tc.expected.hasNonBlankRemainder,
      `${tc.id}: hasNonBlankRemainder`
    );
    assert.equal(
      buf.takeRemainder(),
      tc.expected.remainder,
      `${tc.id}: takeRemainder`
    );
  }
});
