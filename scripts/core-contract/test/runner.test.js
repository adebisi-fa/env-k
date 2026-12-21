const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const http = require("node:http");
const { spawn } = require("node:child_process");

test("runner executes a scenario against a fake core", async () => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "core-contract-home-"));
  const cfg = path.join(home, ".config", "envkey");
  fs.mkdirSync(cfg, { recursive: true });
  fs.writeFileSync(path.join(cfg, "envkey-keystore-fallback.json"), JSON.stringify({
    "root-device-key": { auth: "sandbox-auth" },
  }));

  const appId = "11111111-1111-4111-8111-111111111111";
  const envId = "22222222-2222-4222-8222-222222222222";
  const state = {
    defaultAccountId: "user-1",
    orgUserAccounts: { "user-1": { graph: {
      [appId]: { type: "app", id: appId, name: "parity-app" },
      [envId]: { type: "environment", id: envId, envParentId: appId, environmentRoleId: "role" },
      role: { type: "environmentRole", id: "role", defaultName: "Development" },
    }, envs: {} } },
  };
  const server = http.createServer((req, res) => {
    res.setHeader("content-type", "application/json");
    if (req.url.startsWith("/state")) return res.end(JSON.stringify(state));
    if (req.url === "/action") {
      let body = "";
      req.on("data", (c) => (body += c));
      req.on("end", () => res.end(JSON.stringify({ success: true, body })));
      return;
    }
    res.statusCode = 404;
    res.end("{}");
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const port = server.address().port;

  const scenario = path.join(home, "scenario.json");
  fs.writeFileSync(scenario, JSON.stringify({
    name: "fake",
    target: { appName: "parity-app", environmentName: "Development", variable: "X" },
    steps: [{ action: "envkey/client/UPDATE_ENTRY_VAL", payload: { environmentId: "{{envId}}", entryKey: "{{variable}}" }, expectSuccess: true }],
    asserts: [{ path: "state.envs", present: true }],
  }));
  const out = path.join(home, "out.json");
  const child = spawn(process.execPath, [path.join(__dirname, "..", "runner.js"),
    "--core-url", `http://127.0.0.1:${port}`, "--home", home,
    "--scenario", scenario, "--out", out], { stdio: "pipe" });
  const code = await new Promise((resolve) => child.on("exit", resolve));
  server.close();
  assert.equal(code, 0, fs.readFileSync(out, "utf8"));
  const transcript = JSON.parse(fs.readFileSync(out, "utf8"));
  assert.equal(transcript.scenarios[0].ok, true);
  assert.equal(transcript.scenarios[0].context.envId, envId);
});
