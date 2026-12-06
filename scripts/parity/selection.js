// envk parity harness — corpus selection shared by replay.sh, run_cases.js,
// normalize.js and compare.js.
//
// The default replay is the FULL corpus (no selection). A selection narrows
// which cases execute and compare, in manifest order. `setupCases` are
// state prerequisites from not-yet-ported clusters: replay.sh runs them with
// the TS oracle CLI first, and they are never captured or compared.
//
// CLI:
//   node selection.js build MANIFEST OUT --groups a,b --cases a/x,b/y \
//     [--setup-cases a/x]
const fs = require("fs");

const parseList = (value) => {
  if (!value) return [];
  return String(value)
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
};

const exists = (manifest, group, id) =>
  manifest.groups.some((g) => g.name === group && g.cases.includes(id));

const buildSelection = (manifest, { groups = [], cases = [] }) => {
  const groupSet = new Set(groups);
  const caseSet = new Set(cases);

  for (const group of groups) {
    if (!manifest.groups.some((g) => g.name === group)) {
      throw new Error(`unknown parity group: ${group}`);
    }
  }
  for (const id of cases) {
    const [group, caseId] = id.split("/");
    if (!group || !caseId || !exists(manifest, group, caseId)) {
      throw new Error(`unknown parity case: ${id}`);
    }
  }
  if (groups.length === 0 && cases.length === 0) {
    throw new Error("selection requires --groups and/or --cases");
  }

  const selected = [];
  for (const group of manifest.groups) {
    let ids;
    if (groupSet.has(group.name)) {
      ids = [...group.cases];
    } else {
      ids = group.cases.filter((id) => caseSet.has(group.name + "/" + id));
    }
    if (ids.length) selected.push({ name: group.name, cases: ids });
  }
  return { groups: selected };
};

const validateSetupCases = (manifest, setupCases) => {
  for (const id of setupCases) {
    const [group, caseId] = id.split("/");
    if (!group || !caseId || !exists(manifest, group, caseId)) {
      throw new Error(`unknown parity setup case: ${id}`);
    }
  }
};

const selectionSet = (selection) => {
  const set = new Set();
  for (const group of selection.groups) {
    for (const id of group.cases) set.add(group.name + "/" + id);
  }
  return set;
};

const isSelected = (selection, group, id) =>
  selection.groups.some((g) => g.name === group && g.cases.includes(id));

const selectionCount = (selection) =>
  selection.groups.reduce((sum, g) => sum + g.cases.length, 0);

const argValue = (args, name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};

const main = () => {
  const args = process.argv.slice(2);
  if (args[0] !== "build" || args.length < 3) {
    console.error(
      "usage: node selection.js build MANIFEST OUT [--groups a,b] [--cases a/x] [--setup-cases a/x]"
    );
    process.exit(2);
  }
  const manifest = JSON.parse(fs.readFileSync(args[1], "utf8"));
  const out = args[2];
  const groups = parseList(argValue(args, "--groups"));
  const cases = parseList(argValue(args, "--cases"));
  const setupCases = parseList(argValue(args, "--setup-cases"));
  try {
    const selection = buildSelection(manifest, { groups, cases });
    validateSetupCases(manifest, setupCases);
    fs.writeFileSync(
      out,
      JSON.stringify({ ...selection, setupCases }, null, 2) + "\n"
    );
    console.log(
      `selection: ${selectionCount(selection)} case(s) across ${
        selection.groups.length
      } group(s)` +
        (setupCases.length
          ? `; ${setupCases.length} TS setup case(s): ${setupCases.join(", ")}`
          : "")
    );
  } catch (err) {
    console.error(err.message);
    process.exit(2);
  }
};

module.exports = {
  parseList,
  buildSelection,
  validateSetupCases,
  selectionSet,
  isSelected,
  selectionCount,
};

if (require.main === module) main();
