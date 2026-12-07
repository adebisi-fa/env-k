#!/usr/bin/env node
// Comparator safety tests. Run directly and from replay.js so every gate
// exercises the failure modes the review found:
//   - state-carrying response without state on one side must fail;
//   - diffs present on one side only must fail;
//   - per-config keys must match the committed recording hash, not just shape;
//   - seed updatedAt is compared exactly; session-mutated updatedAt must be a
//     plausible clock (0/garbage fails);
//   - a bad generator/clock value cannot hide behind normalization.

const assert = require("assert");
const fs = require("fs");
const os = require("os");
const path = require("path");

const { compare, normalizeState } = require("./compare");
const { sha256 } = require("./lib/device_state");

const deviceState = { localState: { orgUserAccounts: {} } };

const writeJsonl = (file, rows) =>
  fs.writeFileSync(file, rows.map((r) => JSON.stringify(r)).join("\n") + "\n");

const runCompare = (expectedRows, actualRows, keyHashes) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "envk-compare-test-"));
  const expectedFile = path.join(dir, "expected.jsonl");
  const actualFile = path.join(dir, "actual.jsonl");
  writeJsonl(expectedFile, expectedRows);
  writeJsonl(actualFile, actualRows);
  const result = compare({ expectedFile, actualFile, deviceState, keyHashes });
  fs.rmSync(dir, { recursive: true, force: true });
  return result;
};

const step = (i, responseBody, method = "POST") => ({
  step: i,
  method,
  url: method == "GET" ? "/state" : "/action",
  requestBody: "{}",
  status: 200,
  responseBody,
});

const runCompareTests = () => {
  // 1. Missing state on the actual side must fail even if the envelope matches.
  {
    const expected = [step(1, { success: true, resultAction: {}, state: { graph: {} } })];
    const actual = [step(1, { success: true, resultAction: {} })];
    const res = runCompare(expected, actual);
    assert(
      res.failures.length > 0,
      "missing actual state was accepted"
    );
  }

  // 2. Missing diffs on the actual side must fail.
  {
    const expected = [
      step(1, { graph: {}, envs: {} }, "GET"),
      step(2, { success: true, resultAction: {}, diffs: [{ op: "add", path: "/x", value: 1 }] }),
    ];
    const actual = [step(1, { graph: {}, envs: {} }, "GET"), step(2, { success: true, resultAction: {} })];
    const res = runCompare(expected, actual);
    assert(res.failures.length > 0, "missing actual diffs was accepted");
  }

  // 3. Config key must match the committed hash, not just 22-char base58.
  {
    const realKey = "278u56UoAhDUR5sVFW8EQ8";
    const otherKey = "1111111111111111111111";
    const keyHashes = {
      envs: { "e||env": sha256(Buffer.from(realKey, "utf8")).toString("hex") },
      changesets: {},
    };
    const state = (key) => ({ graph: {}, envs: { "e||env": { key, env: {} } } });
    const good = normalizeState(state(realKey), deviceState, "actual", {
      keyHashes,
    });
    assert.strictEqual(good.violations.length, 0, "matching config key failed");
    const bad = normalizeState(state(otherKey), deviceState, "actual", {
      keyHashes,
    });
    assert(bad.violations.length > 0, "wrong config key was accepted");
  }

  // 4. Seed updatedAt is exact; session-mutated updatedAt is a plausible clock.
  {
    const seedExpected = [step(1, { graph: { o: { updatedAt: 100 } } }, "GET")];
    const seedActual = [step(1, { graph: { o: { updatedAt: 0 } } }, "GET")];
    assert(
      runCompare(seedExpected, seedActual).failures.length > 0,
      "seed updatedAt mismatch was accepted"
    );

    const sessionPaths = new Set(["state/graph/o/updatedAt"]);
    const zero = normalizeState(
      { graph: { o: { updatedAt: 0 } } },
      deviceState,
      "actual",
      { sessionTimestampPaths: sessionPaths }
    );
    assert(zero.violations.length > 0, "implausible updatedAt was accepted");

    const now = new Date("2026-12-07T00:00:00Z").getTime();
    const expected = normalizeState(
      { graph: { o: { updatedAt: now - 1000 } } },
      deviceState,
      "expected",
      { sessionTimestampPaths: sessionPaths }
    );
    const actual = normalizeState(
      { graph: { o: { updatedAt: now } } },
      deviceState,
      "actual",
      { sessionTimestampPaths: sessionPaths }
    );
    assert.strictEqual(expected.violations.length, 0);
    assert.strictEqual(actual.violations.length, 0);
  }

  console.log("COMPARE OK: state/diff presence, key binding, timestamp scope");
};

if (require.main === module) {
  runCompareTests();
}

module.exports = { runCompareTests };
