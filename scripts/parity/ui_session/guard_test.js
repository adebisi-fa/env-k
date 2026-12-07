#!/usr/bin/env node
// Guards that keep the UI-session replay from touching a real HOME.
// Run directly (`node guard_test.js`) and from replay.js before any restart.

const assert = require("assert");
const fs = require("fs");
const os = require("os");
const path = require("path");

const { assertSandboxHome, SANDBOX_ROOT } = require("./lib/replay_core");

const runGuardTests = () => {
  const good = path.join(SANDBOX_ROOT, "envk-guard-test");
  assert.doesNotThrow(() => assertSandboxHome(good));
  assert.doesNotThrow(() => assertSandboxHome(path.join(good, "nested", "home")));

  const bad = [
    "/",
    "/tmp",
    "/tmp/other-home",
    "/tmp/opencode",
    "/tmp/opencode-evil",
    process.env.HOME,
    path.join(process.env.HOME || "/home/nobody", "subdir"),
  ];
  for (const candidate of bad) {
    assert.throws(
      () => assertSandboxHome(candidate),
      /refusing|resolves/,
      `expected guard to reject ${candidate}`
    );
  }

  // A symlink inside the sandbox that points outside must not be accepted.
  const outside = fs.mkdtempSync(path.join("/tmp", "envk-guard-outside-"));
  const link = path.join(SANDBOX_ROOT, `envk-guard-link-${process.pid}`);
  fs.mkdirSync(SANDBOX_ROOT, { recursive: true });
  try {
    fs.rmSync(link, { force: true, recursive: true });
    fs.symlinkSync(outside, link);
    assert.throws(
      () => assertSandboxHome(link),
      /symlink|resolves/,
      "expected guard to reject a symlink out of the sandbox"
    );
  } finally {
    fs.rmSync(link, { force: true, recursive: true });
    fs.rmSync(outside, { force: true, recursive: true });
  }
  console.log("GUARD OK: sandbox HOME guard rejects real/outside paths");
};

if (require.main === module) {
  runGuardTests();
}

module.exports = { runGuardTests };
