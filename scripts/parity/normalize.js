// envk parity harness — normalization / scrubbing of raw captures.
//
// Reads $OUT/_raw/<group>/<case>/{stdout,stderr,exit-code,spec.json,files/}
// and writes scrubbed fixtures to $OUT/<group>/<case>/ plus $OUT/manifest.json.
//
// Group/case order is the capture order (cases.json) — the SAME order is
// written to manifest.json and is the required replay order (stateful cases:
// apps list before create, envs set before commit, ...). Never sort.
//
// spec.json is copied verbatim: run_cases.js resolves all substitutions at
// capture time, so specs are directly replayable. Only stdout/stderr/artifacts
// are scrubbed.
//
// Every rule below is a documented scrub rule (see README "Scrub rules").
// The same rules MUST be applied to Go-port output by the 1.3 CI parity job.
// All data is synthetic local-API data; rules exist for determinism, and any
// value that could resemble live account data (ids, tokens, key material) is
// replaced unconditionally.
const fs = require("fs");
const path = require("path");

const HERE = __dirname;
const HEX64 = "[0-9a-f]{64}";
const ALNUM = "[A-Za-z0-9]";

const SCRUB_RULES = [
  // binary-identity warning: `completion` prints it only when argv.$0 does not
  // end in "envkey" (TS script path, Go `envk` binary) and omits it behind an
  // `envkey` symlink — drop the whole line so the fixture is identical for all
  // three invocation forms (binary identity is the only thing it encodes).
  ["binary-identity", /^Warning! Installing bash completion has unexpected behavior when the binary is not named 'envkey' \(binary is: [^\n]*\)\n?/gm, ""],
  // binary path in stack traces / usage output (same identity category)
  ["cli-path", /\/cli\/envkey-cli\.js/g, "<cli-path>"],
  // sandbox home path inside the capture container
  ["home-path", /\/sandbox/g, "<home>"],
  // identifiers: org/user/device/app/env/branch ids are UUIDs
  ["uuid", new RegExp(`\\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\b`, "gi"), "<uuid>"],
  // timestamps
  ["iso-timestamp", /\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z/g, "<timestamp>"],
  ["datetime", /\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2})?/g, "<timestamp>"],
  ["date", /\d{4}-\d{2}-\d{2}/g, "<date>"],
  // type-preserving fixed sentinel so scrubbed JSON stays parseable
  ["epoch-ms", /\b\d{13}\b/g, "1700000000000"],
  // container/client IP addresses (logs) vary per run
  ["ip", /\b(?:\d{1,3}\.){3}\d{1,3}\b/g, "<ip>"],
  ["relative-time", /\b\d+ (seconds?|minutes?|hours?|days?|weeks?) ago\b/g, "<relative-time>"],
  // ENVKEY triples (id-key[-host]); id is a 64-hex, key is random alnum
  ["envkey-triple", new RegExp(`${HEX64}-${ALNUM}{22}(-localdev-community\\.envkey\\.com:2999)?`, "g"), "<envkey>"],
  // invite encryption token: identityHash_encryptionKey
  ["encryption-token", new RegExp(`${HEX64}_${ALNUM}{22}`, "g"), "<encryption-token>"],
  // invite email token: i_<...>
  ["invite-token", /\bi_[A-Za-z0-9_+/=-]{20,}/g, "<invite-token>"],
  // bare 64-hex hashes (identity hashes, full keys)
  ["hex64", new RegExp(`\\b${HEX64}\\b`, "g"), "<hash>"],
  // JSON secret-ish fields: replace values of key-named fields
  ["json-secret", /("(?:token|key|cliKey|recoveryKey|encryptionKey|identityHash|skey|privkey|pubkey|authToken|signature)"\s*:\s*)"[^"]*"/g, '$1"<secret>"'],
  // long random alnum runs (session tokens, generated keys)
  ["long-token", /\b[A-Za-z0-9+/=_-]{40,}\b/g, "<token>"],
  // org archive encryption key (secureRandomAlphanumeric(22) printed in clear)
  ["archive-key", /(Encryption Key:\n)[A-Za-z0-9]{22}/g, "$1<archive-encryption-key>"],
  // node runtime deprecation warnings — runtime noise, not CLI behavior
  // (also node-version specific; must be identical for the Go port comparison)
  ["node-deprecation", /^\(node:\d+\) \[DEP\d+\] DeprecationWarning:.*\n?/gm, ""],
  ["node-deprecation-hint", /^\(Use `node --trace-deprecation \.\.\.` to show where the warning was created\)\n?/gm, ""],
  // core process status volatility
  ["uptime", /\bup (?:\d+ (?:seconds?|minutes?|hours?|days?)[^\n]*)/gi, "up <uptime>"],
  ["pid", /\b(pid|PID)\s*[:=]?\s*\d+/g, "$1 <pid>"],
  // core status reports the running core's version, which moves with releases
  ["core-version", /^Core version: .*$/gm, "Core version: <version>"],
];

const scrub = (text) => {
  let out = text;
  for (const [, re, repl] of SCRUB_RULES) {
    out = out.replace(re, repl);
  }
  return out;
};

const main = () => {
  const out = process.argv[2];
  const raw = path.join(out, "_raw");
  if (!fs.existsSync(raw)) {
    console.error(`no raw dir: ${raw}`);
    process.exit(1);
  }

  // capture order is authoritative (also the replay order). A filtered
  // replay passes PARITY_SELECTION ({groups:[{name,cases:[id]}]}) so only the
  // executed subset is normalized.
  const selectionPath = process.env.PARITY_SELECTION;
  const cases = selectionPath
    ? JSON.parse(fs.readFileSync(selectionPath, "utf8"))
    : JSON.parse(fs.readFileSync(path.join(HERE, "cases.json"), "utf8"));

  const manifest = {
    cliVersion: "2.5.0",
    cliBuild: "webpack build of public/app/client/cli-ts (envkey-cli.js)",
    api: "community API (public/scripts harness, express runtime :3014 via localdev-community.envkey.com:2999 proxy)",
    order: "groups and cases are listed in capture order; replay MUST follow this order (stateful cases depend on earlier ones)",
    setup: {
      argv: [
        "accounts",
        "accept-invite",
        "--invite-token",
        "<seed.json:inviteToken>",
        "--encryption-token",
        "<seed.json:encryptionToken>",
        "--name",
        "parity-device",
      ],
      note: "fresh sandbox HOME + no core process running; device name parity-device, hostname envkey-parity",
    },
    scrubRules: SCRUB_RULES.map(([name]) => name),
    groups: [],
    groupCount: 0,
    caseCount: 0,
  };

  for (const group of cases.groups) {
    const gdir = path.join(raw, group.name);
    if (!fs.existsSync(gdir)) {
      console.error(`missing raw group: ${group.name}`);
      process.exit(1);
    }
    const caseIds = [];
    for (const c of group.cases) {
      const caseId = typeof c === "string" ? c : c.id;
      const cdir = path.join(gdir, caseId);
      if (!fs.existsSync(cdir)) {
        console.error(`missing raw case: ${group.name}/${caseId}`);
        process.exit(1);
      }
      const dest = path.join(out, group.name, caseId);
      fs.rmSync(dest, { recursive: true, force: true });
      fs.mkdirSync(dest, { recursive: true });
      for (const f of ["stdout.txt", "stderr.txt", "exit-code"]) {
        const src = path.join(cdir, f);
        if (!fs.existsSync(src)) continue;
        const content = fs.readFileSync(src, "utf8");
        fs.writeFileSync(path.join(dest, f), f === "exit-code" ? content : scrub(content));
      }
      // resolved spec is replayable: copy verbatim
      fs.copyFileSync(
        path.join(cdir, "spec.json"),
        path.join(dest, "spec.json")
      );
      // plaintext side-effect artifacts
      const filesSrc = path.join(cdir, "files");
      if (fs.existsSync(filesSrc)) {
        fs.mkdirSync(path.join(dest, "files"), { recursive: true });
        for (const f of fs.readdirSync(filesSrc)) {
          fs.writeFileSync(
            path.join(dest, "files", f),
            scrub(fs.readFileSync(path.join(filesSrc, f), "utf8"))
          );
        }
      }
      caseIds.push(caseId);
      manifest.caseCount++;
    }
    manifest.groups.push({ name: group.name, cases: caseIds });
    manifest.groupCount++;
  }

  fs.writeFileSync(
    path.join(out, "manifest.json"),
    JSON.stringify(manifest, null, 2) + "\n"
  );
  fs.rmSync(raw, { recursive: true, force: true });
  console.log(
    `normalized ${manifest.caseCount} cases across ${manifest.groupCount} groups`
  );
};

main();
