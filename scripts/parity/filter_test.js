// envk parity harness — unit checks for selection.js (no framework).
//
// Run directly (`node filter_test.js`) or via replay.sh, which runs it before
// every replay so the filter logic is exercised by the gate.
const assert = require("assert");
const {
  parseList,
  buildSelection,
  validateSetupCases,
  selectionSet,
  isSelected,
  selectionCount,
} = require("./selection.js");

const manifest = {
  groups: [
    { name: "accounts", cases: ["list", "list-json", "device-settings"] },
    { name: "apps", cases: ["list", "create", "collaborators"] },
    { name: "envs", cases: ["ls", "show"] },
    { name: "branch", cases: ["list", "create"] },
  ],
};

const names = (selection) =>
  selection.groups.map((g) => g.name + ":" + g.cases.join(","));

assert.deepStrictEqual(parseList(" a, b ,,c "), ["a", "b", "c"]);
assert.deepStrictEqual(parseList(""), []);

// group filter keeps manifest order and all cases.
assert.deepStrictEqual(names(buildSelection(manifest, { groups: ["envs", "accounts"] })), [
  "accounts:list,list-json,device-settings",
  "envs:ls,show",
]);

// case filter preserves manifest order, never the requested order.
assert.deepStrictEqual(
  names(buildSelection(manifest, { cases: ["envs/show", "accounts/device-settings", "apps/list"] })),
  ["accounts:device-settings", "apps:list", "envs:show"]
);

// group + case union.
assert.deepStrictEqual(
  names(buildSelection(manifest, { groups: ["apps"], cases: ["envs/ls"] })),
  ["apps:list,create,collaborators", "envs:ls"]
);

assert.throws(() => buildSelection(manifest, { groups: ["nope"] }), /unknown parity group/);
assert.throws(() => buildSelection(manifest, { cases: ["apps/nope"] }), /unknown parity case/);
assert.throws(() => buildSelection(manifest, { cases: ["nope/list"] }), /unknown parity case/);
assert.throws(() => buildSelection(manifest, { cases: ["apps"] }), /unknown parity case/);
assert.throws(() => buildSelection(manifest, {}), /requires --groups/);

// setup cases are validated but are not part of the compared selection.
validateSetupCases(manifest, ["branch/create"]);
assert.throws(() => validateSetupCases(manifest, ["branch/delete"]), /unknown parity setup case/);

const selection = buildSelection(manifest, { groups: ["accounts", "envs"] });
assert.strictEqual(selectionCount(selection), 5);
assert.strictEqual(isSelected(selection, "envs", "show"), true);
assert.strictEqual(isSelected(selection, "apps", "list"), false);
assert.deepStrictEqual(
  [...selectionSet(selection)].sort(),
  [
    "accounts/device-settings",
    "accounts/list",
    "accounts/list-json",
    "envs/ls",
    "envs/show",
  ]
);

console.log("FILTER TEST OK: selection semantics (order, union, validation)");
