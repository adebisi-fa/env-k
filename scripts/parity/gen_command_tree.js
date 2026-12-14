#!/usr/bin/env node
// Generate the Go gate fixture (cli/internal/cmd/testdata/command_tree.json)
// from the frozen TS CLI 2.5.0 source — the oracle. The gate asserts the Go
// command tree is a superset of this list, so any TS command, group alias, or
// top-level alias missing from Go fails `go test ./internal/cmd`.
//
// usage: node scripts/parity/gen_command_tree.js [OUT]
//   OUT default: public/app/client/cli/internal/cmd/testdata/command_tree.json
'use strict';
const fs = require('fs');
const path = require('path');

const HERE = __dirname;
const CMD = path.resolve(HERE, '../../public/app/client/cli-ts/src/commands');
const OUT =
  process.argv[2] ||
  path.resolve(
    HERE,
    '../../public/app/client/cli/internal/cmd/testdata/command_tree.json'
  );

const read = (f) => fs.readFileSync(f, 'utf8');
const strip = (s) => s.replace(/\/\/[^\n]*$/gm, '');

// Names from `export const command = ["a [x]", "alias"]` or a bare string.
function commandNames(src) {
  const m = strip(src).match(/export const command\s*=\s*(\[[^\n]*\]|"[^"]*")/);
  if (!m) return null;
  return m[1].startsWith('[')
    ? [...m[1].matchAll(/["']([^"']+)["']/g)].map((x) => x[1])
    : [m[1].slice(1, -1)];
}

// Group name(s) from `yargs.command([...]|"name", ...)` in a group file.
function groupNames(file) {
  const m = strip(read(file)).match(/yargs\.command\(\s*(\[[^\]]*\]|"[^"]*")/);
  if (!m) return null;
  const names = m[1].startsWith('[')
    ? [...m[1].matchAll(/["']([^"']+)["']/g)].map((x) => x[1])
    : [m[1].slice(1, -1)];
  return names.map((n) => n.split(/\s+/)[0]);
}

const head = (name) => name.split(/\s+/)[0];

const GROUPS = {
  accounts: 'accounts_cmd', apps: 'apps_cmd', archives: 'archives_cmd',
  blocks: 'blocks_cmd', branch: 'branch_cmd', cli_keys: 'clikeys_cmd',
  core: 'core_cmd', devices: 'devices_cmd', envs: 'envs_cmd', host: 'host_cmd',
  local_keys: 'localkeys_cmd', org: 'org_cmd', rbac: 'rbac_cmd',
  servers: 'serverkeys_cmd', teams: 'teams_cmd', users: 'users_cmd',
  versions: 'versions_cmd',
};
const STANDALONE = ['init', 'logs', 'completion'];

const paths = new Set();
const add = (p) => paths.add(p);

for (const [groupFile, dir] of Object.entries(GROUPS)) {
  const names = groupNames(path.join(CMD, groupFile + '.ts'));
  if (!names) throw new Error(`no group names in ${groupFile}.ts`);
  const [primary, ...groupAliases] = names;
  add(`envk ${primary}`);
  groupAliases.forEach((a) => add(`envk ${a}`));
  for (const f of fs.readdirSync(path.join(CMD, dir)).filter((f) => f.endsWith('.ts'))) {
    const names = commandNames(read(path.join(CMD, dir, f)));
    if (!names) continue; // helper file, not a command module
    const real = names.filter((n) => n !== '$0');
    if (!real.length) continue; // group default handler ($0)
    add(`envk ${primary} ${head(real[0])}`);
    real.slice(1).forEach((a) => add(`envk ${primary} ${head(a)}`));
  }
}

for (const s of STANDALONE) {
  const names = groupNames(path.join(CMD, s + '.ts'));
  if (!names) throw new Error(`no standalone names in ${s}.ts`);
  names.forEach((n) => add(`envk ${n}`));
}

// aliases.ts re-registers leaf commands at the top level, e.g.
// `import * as signIn from "./accounts_cmd/sign_in"` -> `envk sign-in`.
// One entry rewrites its command name with .replace(); honor it.
{
  const src = strip(read(path.join(CMD, 'aliases.ts')));
  const imports = {};
  for (const m of src.matchAll(/import \* as (\w+) from ["']([^"']+)["']/g)) {
    imports[m[1]] = path.resolve(CMD, m[2] + '.ts');
  }
  for (const m of src.matchAll(/yargs\.command\(\s*(\w+)\.command(\.replace\(\s*"([^"]*)",\s*"([^"]*)"\s*\))?/g)) {
    const [, mod, , from, to] = m;
    let names = commandNames(read(imports[mod]));
    if (!names) throw new Error(`aliases.ts: no command in ${mod}`);
    let name = head(names[0]);
    if (from) name = name.replace(from, to);
    add(`envk ${name}`);
  }
}

const sorted = [...paths].sort();
fs.writeFileSync(OUT, JSON.stringify(sorted, null, 2) + '\n');
console.error(`wrote ${sorted.length} paths to ${OUT}`);
