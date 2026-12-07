// envk parity harness — fixture tree comparison with per-case stderr policy.
//
// usage: node compare.js EXPECTED_DIR ACTUAL_DIR
//
// Compares every file byte-for-byte, except stderr.txt for cases whose
// spec.json carries "skipStderr": true. Those are the known-error fixtures
// (README "Known TS-2.5.0 / community-API quirks"): exit code + scrubbed stdout
// are the contract, stderr (JS stack traces / implementation-specific error
// text) is not comparable across the TS CLI and the Go port.
//
// Exit codes: 0 identical, 1 differences, 2 bad invocation.
const fs = require("fs");
const path = require("path");
const { spawnSync } = require("child_process");
const { selectionSet } = require("./selection.js");

const [expectedDir, actualDir] = process.argv.slice(2);
if (!expectedDir || !actualDir) {
  console.error("usage: node compare.js EXPECTED_DIR ACTUAL_DIR");
  process.exit(2);
}

const listFiles = (root) => {
  const files = [];
  const walk = (dir, rel) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const entryRel = rel ? path.join(rel, entry.name) : entry.name;
      const entryPath = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(entryPath, entryRel);
      else if (entry.isFile()) files.push(entryRel);
    }
  };
  walk(root, "");
  return files.sort();
};

const readSpec = (root, relFile) => {
  const specPath = path.join(root, path.dirname(relFile), "spec.json");
  try {
    return JSON.parse(fs.readFileSync(specPath, "utf8"));
  } catch (err) {
    return null;
  }
};

const skipStderr = (relFile) => {
  if (path.basename(relFile) !== "stderr.txt") return false;
  const spec = readSpec(expectedDir, relFile) ?? readSpec(actualDir, relFile);
  return spec?.skipStderr === true;
};

// Filtered replay: compare only the selected cases; the subset manifest is
// not the full-corpus manifest, so it is excluded from the diff. Any extra
// files the replay produced (including unselected cases) are still reported.
const selectionPath = process.env.PARITY_SELECTION;
const selected = selectionPath
  ? selectionSet(JSON.parse(fs.readFileSync(selectionPath, "utf8")))
  : null;
const caseOf = (relFile) => {
  const parts = relFile.split(path.sep);
  return parts.length >= 3 ? parts[0] + "/" + parts[1] : null;
};

const expected = new Set(
  listFiles(expectedDir).filter((relFile) => {
    if (!selected) return true;
    if (relFile === "manifest.json") return false;
    return selected.has(caseOf(relFile));
  })
);
const actual = new Set(
  listFiles(actualDir).filter(
    (relFile) => !selected || relFile !== "manifest.json"
  )
);
const all = [...new Set([...expected, ...actual])].sort();
let differences = 0;

for (const relFile of all) {
  if (!expected.has(relFile)) {
    console.log(`EXTRA (replay only): ${relFile}`);
    differences++;
    continue;
  }
  if (!actual.has(relFile)) {
    console.log(`MISSING (expected only): ${relFile}`);
    differences++;
    continue;
  }
  if (skipStderr(relFile)) continue;

  const expectedPath = path.join(expectedDir, relFile);
  const actualPath = path.join(actualDir, relFile);
  if (fs.readFileSync(expectedPath).equals(fs.readFileSync(actualPath))) continue;

  differences++;
  console.log(`DIFF: ${relFile}`);
  const diff = spawnSync("diff", ["-u", expectedPath, actualPath], {
    encoding: "utf8",
  });
  if (diff.stdout) process.stdout.write(diff.stdout);
  if (diff.status === null) {
    console.log("(diff command failed; files differ)");
  }
}

if (differences > 0) {
  console.log(`${differences} file(s) differ`);
  process.exit(1);
}
console.log(
  `identical (${all.length} files compared; skipStderr honored` +
    (selected ? `; selection ${selected.size} case(s))` : ")")
);
