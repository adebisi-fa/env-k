#!/usr/bin/env ts-node
/**
 * Parity oracle — the per-cluster gate for the Go server port.
 *
 * Compares two captured fixture sets: a baseline (from the TS server) and a
 * candidate (from the Go server), and reports per-fixture differences.
 *
 * Comparison rules (from the spike findings):
 *  - status: exact
 *  - headers: compared as captured (capture.ts already drops volatile
 *    transport headers and sorts keys)
 *  - JSON bodies: deep-compared ORDER-INSENSITIVELY — Go's encoding/json sorts
 *    map keys while Node preserves insertion order, so key order is not protocol
 *  - non-JSON bodies (raw text / empty): compared byte-for-byte via rawBody
 *
 * Usage:
 *   npx ts-node scripts/parity-server/compare.ts \
 *     --baseline  scripts/parity-server/fixtures/ \
 *     --candidate scripts/parity-server/fixtures-go/
 *
 * Exit 0 = parity; non-zero = diffs found (blocks the cluster gate).
 */
import * as fs from "fs";
import * as path from "path";

const args = process.argv.slice(2);
const arg = (flag: string, dflt?: string) =>
  args.includes(flag) ? args[args.indexOf(flag) + 1] : dflt;
const baselineDir = arg("--baseline", "scripts/parity-server/fixtures/");
const candidateDir = arg("--candidate", "scripts/parity-server/fixtures-replay/");
const file = arg("--file", "http.json");
// Optional comma-separated subset — a cluster gate compares only the routes that
// cluster implements (later clusters add their fixtures to the baseline).
const only = arg("--only") ? new Set(arg("--only").split(",")) : null;

interface Fixture {
  name: string;
  response: { status: number; headers: Record<string, string>; body: any; rawBody?: string };
}

const load = (dir: string): Map<string, Fixture> => {
  const arr: Fixture[] = JSON.parse(fs.readFileSync(path.join(dir, file), "utf8"));
  return new Map(arr.map((f) => [f.name, f]));
};

// Canonicalize a parsed JSON value so object key order does not matter.
const canon = (v: any): any => {
  if (Array.isArray(v)) return v.map(canon);
  if (v && typeof v === "object") {
    const out: Record<string, any> = {};
    for (const k of Object.keys(v).sort()) out[k] = canon(v[k]);
    return out;
  }
  return v;
};
const isJson = (b: any) => b !== null && typeof b === "object";

const baseline = load(baselineDir);
const candidate = load(candidateDir);

let diffs = 0;
let names = [...new Set([...baseline.keys(), ...candidate.keys()])].sort();
if (only) {
  for (const n of only) {
    if (!baseline.has(n) && !candidate.has(n)) {
      console.log(`--only names a fixture missing from both captures: ${n}`);
      diffs++;
    }
  }
  names = names.filter((n) => only.has(n));
}
for (const name of names) {
  const b = baseline.get(name);
  const c = candidate.get(name);
  if (!b) { console.log(`MISSING in baseline:  ${name}`); diffs++; continue; }
  if (!c) { console.log(`MISSING in candidate: ${name}`); diffs++; continue; }

  const problems: string[] = [];
  if (b.response.status !== c.response.status)
    problems.push(`status ${b.response.status} != ${c.response.status}`);
  if (JSON.stringify(canon(b.response.headers)) !== JSON.stringify(canon(c.response.headers)))
    problems.push("headers differ");
  if (isJson(b.response.body) && isJson(c.response.body)) {
    if (JSON.stringify(canon(b.response.body)) !== JSON.stringify(canon(c.response.body)))
      problems.push("json body differs");
  } else if ((b.response.rawBody ?? "") !== (c.response.rawBody ?? "")) {
    problems.push("raw body differs");
  }

  if (problems.length) { console.log(`DIFF ${name}: ${problems.join("; ")}`); diffs++; }
  else console.log(`ok   ${name}`);
}

console.log(diffs === 0 ? `\nPARITY OK (${names.length} fixtures)` : `\n${diffs} fixture(s) differ`);
process.exit(diffs === 0 ? 0 : 1);
