const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

const dir = fs.mkdtempSync(path.join(os.tmpdir(), "core-contract-"));
const write = (name, data) => {
  const file = path.join(dir, name);
  fs.writeFileSync(file, JSON.stringify(data));
  return file;
};
const run = (script, args) =>
  spawnSync(process.execPath, [path.join(__dirname, "..", script), ...args], {
    encoding: "utf8",
  });

test("normalize aliases ids and drops volatile fields", () => {
  const input = write("in.json", {
    scenarios: [{
      payload: {
        graph: { "11111111-1111-4111-8111-111111111111": { id: "11111111-1111-4111-8111-111111111111" } },
        updatedAt: 1,
        lastActiveAt: 2,
      },
    }],
  });
  const out = path.join(dir, "out.json");
  const normalized = run("normalize.js", [input, out]);
  assert.equal(normalized.status, 0, normalized.stderr);
  const data = JSON.parse(fs.readFileSync(out, "utf8"));
  assert.match(Object.keys(data.scenarios[0].payload.graph)[0], /^<id:[0-9a-f]{8}>$/);
  assert.equal(data.scenarios[0].payload.updatedAt, undefined);
  assert.equal(data.scenarios[0].payload.lastActiveAt, undefined);
});

test("normalize aliases ids embedded in composite paths", () => {
  const id = "22222222-2222-4222-8222-222222222222";
  const input = write("composite.json", {
    path: `keys/keyableParents/${id}/generatedEnvkey/env/data`,
    id,
  });
  const out = path.join(dir, "composite-out.json");
  const normalized = run("normalize.js", [input, out]);
  assert.equal(normalized.status, 0, normalized.stderr);
  const data = JSON.parse(fs.readFileSync(out, "utf8"));
  assert.match(data.path, /^keys\/keyableParents\/<id:[0-9a-f]{8}>\/generatedEnvkey\/env\/data$/);
  assert.match(data.id, /^<id:[0-9a-f]{8}>$/);
});

test("normalize keeps env values so a no-op commit fails compare", () => {
  const make = (name, val) => write(name, {
    scenarios: [{
      scenario: "probe",
      context: { envId: "11111111-1111-4111-8111-111111111111" },
      state: { envs: { "11111111-1111-4111-8111-111111111111||env": { env: { A: { val } } } } },
    }],
  });
  const a = make("a-state.json", "one");
  const b = make("b-state.json", "two");
  const aOut = path.join(dir, "a-state.norm.json");
  const bOut = path.join(dir, "b-state.norm.json");
  assert.equal(run("normalize.js", [a, aOut]).status, 0);
  assert.equal(run("normalize.js", [b, bOut]).status, 0);
  const compared = run("compare.js", [aOut, bOut]);
  assert.equal(compared.status, 1);
  assert.match(compared.stdout, /state\.envs/);
});

test("normalize keeps long plaintext such as action types", () => {
  const input = write("long.json", {
    action: { type: "envkey/client/UPDATE_ENTRY_VAL" },
    path: "/variables/CORE_CONTRACT_LOCAL",
  });
  const out = path.join(dir, "long-out.json");
  const normalized = run("normalize.js", [input, out]);
  assert.equal(normalized.status, 0, normalized.stderr);
  const data = JSON.parse(fs.readFileSync(out, "utf8"));
  assert.equal(data.action.type, "envkey/client/UPDATE_ENTRY_VAL");
  assert.equal(data.path, "/variables/CORE_CONTRACT_LOCAL");
});

test("normalize keeps changeset diffs and drops the raw state projection", () => {
  const input = write("state.json", {
    scenarios: [{
      scenario: "probe",
      state: { envs: { "env||env": { env: { A: { val: "1" } } } } },
      steps: [{
        action: "envkey/client/COMMIT_ENVS",
        result: { diffs: [{ op: "remove", path: "/11111111-1111-4111-8111-111111111111" }] },
        fetchEnv: { plain: [{ payload: { diffs: [{ op: "add", path: "/variables/A" }], reverse: [] } }] },
      }],
    }],
  });
  const out = path.join(dir, "state-out.json");
  const normalized = run("normalize.js", [input, out]);
  assert.equal(normalized.status, 0, normalized.stderr);
  const data = JSON.parse(fs.readFileSync(out, "utf8"));
  assert.deepEqual(data.scenarios[0].state.envs["env||env"], { env: { A: { val: "1" } } });
  assert.deepEqual(data.scenarios[0].steps[0].fetchEnv.plain[0].payload.diffs, [{ op: "add", path: "/variables/A" }]);
  assert.equal(data.scenarios[0].steps[0].result.diffs, undefined);
});

test("compare reports a path and fails", () => {
  const a = write("a.json", { x: { y: 1 } });
  const b = write("b.json", { x: { y: 2 } });
  const result = run("compare.js", [a, b]);
  assert.equal(result.status, 1);
  assert.match(result.stdout, /DIFF x\.y/);
});
