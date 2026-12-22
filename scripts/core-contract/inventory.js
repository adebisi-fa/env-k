#!/usr/bin/env node
// Core-contract coverage inventory. Extracts action names, core routes, and WS
// types from the TS core sources and the Go core tables, then checks every item
// is classified in coverage.json.
const fs = require("fs");
const path = require("path");

const root = path.resolve(process.argv.includes("--root")
  ? process.argv[process.argv.indexOf("--root") + 1]
  : path.join(__dirname, "..", ".."));

const walk = (dir, out = []) => {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full, out);
    else if (entry.isFile()) out.push(full);
  }
  return out;
};

const actionPattern = /envkey\/(?:api|client)\/[A-Z][A-Z0-9_]+/g;
const collect = (files) => {
  const names = new Set();
  for (const file of files) {
    const text = fs.readFileSync(file, "utf8");
    for (const match of text.match(actionPattern) ?? []) names.add(match);
  }
  return names;
};

const tsFiles = [
  ...walk(path.join(root, "public/app/client/core_process/src")).filter((f) => f.endsWith(".ts")),
  path.join(root, "public/app/core/src/types/api/action_type.ts"),
  path.join(root, "public/app/core/src/types/client/action_type.ts"),
];
const goFiles = walk(path.join(root, "public/app/client/cli/internal/coreproc")).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"));

const tsActions = collect(tsFiles);
const goActions = collect(goFiles);

const routePattern = /app\.(get|post)\(\s*"([^"]+)"/g;
const tsRoutes = new Set();
const serverSource = fs.readFileSync(
  path.join(root, "public/app/client/core_process/src/server.ts"), "utf8");
for (const match of serverSource.matchAll(routePattern)) {
  tsRoutes.add(`${match[1].toUpperCase()} ${match[2]}`);
}

const goRoutes = new Set();
const goRouteFiles = [
  path.join(root, "public/app/client/cli/internal/coreproc/server/server.go"),
];
for (const file of goRouteFiles) {
  const text = fs.readFileSync(file, "utf8");
  const handlePattern = /HandleFunc\("([^"]+)"[^\n]*\.Methods\(http\.Method(Get|Post)\)/g;
  for (const match of text.matchAll(handlePattern)) {
    goRoutes.add(`${match[2].toUpperCase()} ${match[1]}`);
  }
}
const missingRoutes = [...tsRoutes].filter((route) => !goRoutes.has(route));

const wsTypes = (files) => {
  const types = new Set();
  for (const file of files) {
    const text = fs.readFileSync(file, "utf8");
    for (const match of text.matchAll(/type\s*:\s*"(diffs|update|closing|envActionStatus|importStatus)"/g)) {
      types.add(match[1]);
    }
    for (const match of text.matchAll(/wsType\w+\s*=\s*"(diffs|update|closing|envActionStatus|importStatus)"/g)) {
      types.add(match[1]);
    }
  }
  return types;
};
const tsWs = wsTypes(walk(path.join(root, "public/app/client/core_process/src")).filter((f) => f.endsWith(".ts")));
const goWs = wsTypes(goFiles);
const coveragePath = path.join(__dirname, "coverage.json");
const coverage = fs.existsSync(coveragePath)
  ? JSON.parse(fs.readFileSync(coveragePath, "utf8"))
  : { excluded: {} };
const excluded = coverage.excluded ?? {};
const wsExcluded = coverage.wsExcluded ?? {};
const missingWs = [...tsWs].filter((type) => !goWs.has(type) && !wsExcluded[type]);

const rows = [];
for (const action of [...tsActions].sort()) {
  const inGo = goActions.has(action);
  const exclusion = excluded[action];
  let status;
  if (inGo) status = "implemented";
  else if (exclusion) status = "excluded";
  else status = "MISSING";
  rows.push({ action, side: "ts", status, reason: exclusion ?? "" });
}
for (const action of [...goActions].sort()) {
  if (tsActions.has(action)) continue;
  rows.push({ action, side: "go", status: "go-only", reason: "" });
}

const missing = rows.filter((r) => r.status === "MISSING");
const markdown = [
  "# Core contract inventory",
  "",
  `Generated from ${tsFiles.length} TS and ${goFiles.length} Go files.`,
  "",
  "| Action | Source | Status | Reason |",
  "| --- | --- | --- | --- |",
  ...rows.map((r) => `| \`${r.action}\` | ${r.side} | ${r.status} | ${r.reason} |`),
  "",
  "| Route | Source | Status |",
  "| --- | --- | --- |",
  ...[...tsRoutes].sort().map((route) => `| \`${route}\` | ts | ${goRoutes.has(route) ? "implemented" : "MISSING"} |`),
  ...[...goRoutes].sort().filter((route) => !tsRoutes.has(route)).map((route) => `| \`${route}\` | go | go-only |`),
  "",
  "| WS type | Source | Status | Reason |",
  "| --- | --- | --- | --- |",
  ...[...tsWs].sort().map((type) => {
    const status = goWs.has(type) ? "implemented" : wsExcluded[type] ? "excluded" : "MISSING";
    const reason = wsExcluded[type] ? ` | ${wsExcluded[type]} |` : " | |";
    return `| \`${type}\` | ts | ${status}${reason}`;
  }),
  ...[...goWs].sort().filter((type) => !tsWs.has(type)).map((type) => `| \`${type}\` | go | go-only | |`),
  "",
];
fs.writeFileSync(path.join(__dirname, "coverage-report.md"), markdown.join("\n"));

console.log(`actions: ts=${tsActions.size} go=${goActions.size} missing=${missing.length}`);
for (const row of missing) console.log(`MISSING ${row.action}`);
console.log(`routes: ts=${tsRoutes.size} go=${goRoutes.size} missing=${missingRoutes.length}`);
for (const route of missingRoutes) console.log(`MISSING ${route}`);
console.log(`ws: ts=${tsWs.size} go=${goWs.size} missing=${missingWs.length}`);
for (const type of missingWs) console.log(`MISSING ws ${type}`);
for (const [type, reason] of Object.entries(wsExcluded)) {
  if (tsWs.has(type) && !goWs.has(type)) console.log(`excluded ws ${type}: ${reason}`);
}
process.exit(missing.length === 0 && missingRoutes.length === 0 && missingWs.length === 0 ? 0 : 1);
