// envk parity harness — normalization / scrubbing of raw captures.
//
// Reads $OUT/_raw/<group>/<case>/{stdout.txt,stderr.txt,exit-code,spec.json}
// and writes scrubbed fixtures to $OUT/<group>/<case>/ plus $OUT/manifest.json.
//
// Every rule below is a documented scrub rule (see README "Scrub rules").
// The same rules MUST be applied to Go-port output by the 1.3 CI parity job.
// All data is synthetic local-API data; rules exist for determinism, and any
// value that could resemble live account data (ids, tokens, key material) is
// replaced unconditionally.
const fs = require("fs");
const path = require("path");

const HEX64 = "[0-9a-f]{64}";
const ALNUM = "[A-Za-z0-9]";

const SCRUB_RULES = [
  // sandbox home path inside the capture container
  ["home-path", /\/sandbox/g, "<home>"],
  // identifiers: org/user/device/app/env/branch ids are UUIDs
  ["uuid", new RegExp(`\\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\\b`, "gi"), "<uuid>"],
  // timestamps
  ["iso-timestamp", /\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z/g, "<timestamp>"],
  ["datetime", /\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2})?/g, "<timestamp>"],
  ["date", /\d{4}-\d{2}-\d{2}/g, "<date>"],
  ["epoch-ms", /\b\d{13}\b/g, "<epoch-ms>"],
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

  const manifest = {
    cliVersion: "2.5.0",
    cliBuild: "webpack build of public/app/client/cli (envkey-cli.js)",
    api: "community API (public/scripts harness, express runtime :3014 via localdev-community.envkey.com:2999 proxy)",
    scrubRules: SCRUB_RULES.map(([name]) => name),
    groups: [],
    groupCount: 0,
    caseCount: 0,
  };

  for (const group of fs.readdirSync(raw).sort()) {
    if (group.startsWith("_")) continue; // _setup logs
    const gdir = path.join(raw, group);
    if (!fs.statSync(gdir).isDirectory()) continue;
    const caseIds = [];
    for (const caseId of fs.readdirSync(gdir).sort()) {
      const cdir = path.join(gdir, caseId);
      const dest = path.join(out, group, caseId);
      fs.rmSync(dest, { recursive: true, force: true });
      fs.mkdirSync(dest, { recursive: true });
      for (const f of ["stdout.txt", "stderr.txt", "exit-code", "spec.json"]) {
        const src = path.join(cdir, f);
        if (!fs.existsSync(src)) continue;
        const content = fs.readFileSync(src, "utf8");
        fs.writeFileSync(path.join(dest, f), f === "exit-code" ? content : scrub(content));
      }
      caseIds.push(caseId);
      manifest.caseCount++;
    }
    manifest.groups.push({ name: group, cases: caseIds });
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
