#!/usr/bin/env node
// Replay the committed UI-session request trace against a core process.
//
// usage: replay.js --core ts|go [--go-bin PATH] [--out DIR] [--home DIR]
//                  [--trace FILE]
//
// ts  = frozen TS core bundle (the oracle; proves the comparator isn't
//       tailored to the Go implementation)
// go  = the built Go CLI (`envk core serve`)
//
// The runner restores the committed post-invite DB snapshot, copies the
// committed synthetic device state into a fresh sandbox HOME, starts the core,
// sends every recorded request in order with byte-identical bodies, and then
// compares the responses using compare.js's committed normalization rules.

const path = require("path");
const fs = require("fs");

const { replay } = require("./lib/replay_core");
const { compare } = require("./compare");
const { loadDeviceState } = require("./lib/device_state");
const { runGuardTests } = require("./guard_test");
const { runCompareTests } = require("./compare_test");

const arg = (args, flag) => {
  const i = args.indexOf(flag);
  return i >= 0 ? args[i + 1] : undefined;
};

const main = async () => {
  const args = process.argv.slice(2);
  const core = arg(args, "--core") || "ts";
  const goBin = arg(args, "--go-bin");
  const homeDir =
    arg(args, "--home") ||
    `/tmp/opencode/envk-ui-session-${core}-home`;
  const outDir =
    arg(args, "--out") ||
    path.resolve(
      __dirname,
      "out",
      `${core}-${new Date().toISOString().replace(/[:.]/g, "-")}`
    );

  if (core == "go" && !goBin) {
    console.error("--go-bin is required with --core go");
    process.exit(2);
  }
  if (goBin && !fs.existsSync(goBin)) {
    console.error(`no such Go binary: ${goBin}`);
    process.exit(2);
  }

  runGuardTests();
  runCompareTests();
  const actualFile = await replay({
    kind: core,
    goBin,
    outDir,
    homeDir,
    traceFile: arg(args, "--trace"),
  });
  const configDir = path.join(homeDir, ".config", "envkey");
  const deviceState = loadDeviceState(homeDir, configDir);
  const keyHashesFile = path.join(
    __dirname,
    "fixtures",
    "config-key-hashes.json"
  );
  const keyHashes = JSON.parse(fs.readFileSync(keyHashesFile, "utf8"));
  const { failures, total } = compare({
    expectedFile: path.join(__dirname, "fixtures", "http-trace.jsonl"),
    actualFile,
    deviceState,
    keyHashes,
  });
  const summary = [
    `core: ${core}${goBin ? ` (${goBin})` : ""}`,
    `actual: ${actualFile}`,
    `steps: ${total}`,
    failures.length
      ? `SESSION REPLAY FAIL: ${failures.length} difference(s)`
      : "SESSION REPLAY OK: all requests matched",
    ...failures.map((f) => "  " + f),
    "",
  ].join("\n");
  fs.writeFileSync(path.join(outDir, "compare.log"), summary);
  process.stdout.write(summary);
  if (failures.length) {
    process.exit(1);
  }
};

main().catch((err) => {
  console.error(err.stack || err.message);
  process.exit(1);
});
