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
  assert.deepEqual(Object.keys(data.scenarios[0].payload.graph), ["<id:1>"]);
  assert.equal(data.scenarios[0].payload.updatedAt, undefined);
  assert.equal(data.scenarios[0].payload.lastActiveAt, undefined);
});

test("compare reports a path and fails", () => {
  const a = write("a.json", { x: { y: 1 } });
  const b = write("b.json", { x: { y: 2 } });
  const result = run("compare.js", [a, b]);
  assert.equal(result.status, 1);
  assert.match(result.stdout, /DIFF x\.y/);
});
