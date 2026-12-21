#!/usr/bin/env node
// Deep diff for normalized core-contract transcripts.
const fs = require("fs");

const [expectedPath, actualPath] = process.argv.slice(2);
if (!expectedPath || !actualPath) {
  console.error("usage: compare.js EXPECTED.json ACTUAL.json");
  process.exit(2);
}
const expected = JSON.parse(fs.readFileSync(expectedPath, "utf8"));
const actual = JSON.parse(fs.readFileSync(actualPath, "utf8"));

const diffs = [];
const walk = (a, b, path) => {
  if (JSON.stringify(a) === JSON.stringify(b)) return;
  if (Array.isArray(a) && Array.isArray(b)) {
    const n = Math.max(a.length, b.length);
    for (let i = 0; i < n; i++) walk(a[i], b[i], `${path}[${i}]`);
    return;
  }
  if (a && b && typeof a === "object" && typeof b === "object") {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
    for (const key of [...keys].sort()) walk(a[key], b[key], path ? `${path}.${key}` : key);
    return;
  }
  diffs.push({ path, expected: a, actual: b });
};

walk(expected, actual, "");
if (diffs.length === 0) {
  console.log("transcripts match");
  process.exit(0);
}
for (const diff of diffs.slice(0, 50)) {
  console.log(`DIFF ${diff.path}`);
  console.log(`  ts: ${JSON.stringify(diff.expected)}`);
  console.log(`  go: ${JSON.stringify(diff.actual)}`);
}
console.log(`${diffs.length} difference(s)`);
process.exit(1);
