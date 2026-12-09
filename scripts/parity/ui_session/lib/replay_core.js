// Shared replay runner for the recorded UI session (task 4.2).
//
// Both the Go core process and the frozen TS oracle are driven the same way:
// restore the committed post-invite DB snapshot, copy the committed synthetic
// device state into a fresh sandbox HOME, start the core, send the recorded
// requests in order with byte-identical bodies, then stop the core. The
// comparison lives in compare.js.

const { spawn, spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");
const net = require("net");

const { encryptedAuthToken } = require("./device_state");

const REPO = path.resolve(__dirname, "../../../..");
const SESSION_DIR = path.resolve(__dirname, "..");
const STATE_DIR = path.join(SESSION_DIR, "state");
const FIXTURES_DIR = path.join(SESSION_DIR, "fixtures");
const DEFAULT_PORT = 19047;
const STATUS_PORT = 19049;
const SANDBOX_ROOT = "/tmp/opencode";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const readJsonl = (file) =>
  fs
    .readFileSync(file, "utf8")
    .split("\n")
    .filter((line) => line.trim())
    .map((line) => JSON.parse(line));

const portBusy = (port) =>
  new Promise((resolve) => {
    const socket = net.connect({ port, host: "127.0.0.1" });
    socket.setTimeout(300);
    socket.on("connect", () => {
      socket.destroy();
      resolve(true);
    });
    socket.on("error", () => resolve(false));
    socket.on("timeout", () => {
      socket.destroy();
      resolve(false);
    });
  });

const assertPortsFree = async () => {
  for (const port of [DEFAULT_PORT, 19048, STATUS_PORT]) {
    if (await portBusy(port)) {
      throw new Error(
        `refusing to replay: 127.0.0.1:${port} is already in use ` +
          "(user daemon safety; stop it or free the port first)"
      );
    }
  }
};

const dockerMysql = (sql) => {
  const res = spawnSync(
    "docker",
    ["exec", "-i", "envkey_community_mysql8", "mysql", "envkey_development_community"],
    { input: sql }
  );
  if (res.status !== 0) {
    throw new Error(
      `mysql snapshot restore failed: ${res.stderr && res.stderr.toString()}`
    );
  }
};

// The community API keeps pooled connections sleeping on the schema; a
// mysqldump restore (DROP TABLE) blocks on their metadata locks. Killing the
// sleeping sessions is the same workaround task 4.1 used; they reconnect.
const killSleepingDbSessions = () => {
  const res = spawnSync(
    "docker",
    [
      "exec",
      "envkey_community_mysql8",
      "mysql",
      "-N",
      "-e",
      "SELECT id FROM information_schema.processlist WHERE db='envkey_development_community' AND command='Sleep'",
    ],
    { encoding: "utf8" }
  );
  const ids = (res.stdout || "")
    .split(/\s+/)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const id of ids) {
    spawnSync("docker", [
      "exec",
      "envkey_community_mysql8",
      "mysql",
      "-e",
      `KILL ${id}`,
    ]);
  }
};

const restoreDbSnapshot = async () => {
  killSleepingDbSessions();
  await sleep(300);
  const sql = fs.readFileSync(path.join(STATE_DIR, "db-after-invite.sql"));
  dockerMysql(sql);
};

// The replay only ever deletes/creates a sandbox HOME. Refuse anything outside
// the dedicated /tmp/opencode prefix, the caller's real home, the prefix root
// itself, or a symlink that could redirect writes into real state.
const assertSandboxHome = (homeDir) => {
  const resolved = path.resolve(String(homeDir));
  if (resolved === SANDBOX_ROOT || !resolved.startsWith(SANDBOX_ROOT + path.sep)) {
    throw new Error(
      `refusing sandbox HOME outside ${SANDBOX_ROOT}/<name>: ${resolved}`
    );
  }
  const realHome = process.env.HOME ? fs.realpathSync(process.env.HOME) : null;
  if (realHome && (resolved === realHome || resolved.startsWith(realHome + path.sep))) {
    throw new Error(`refusing to use the real HOME as a sandbox: ${resolved}`);
  }
  if (resolved === path.parse(resolved).root) {
    throw new Error(`refusing filesystem root as a sandbox: ${resolved}`);
  }
  fs.mkdirSync(SANDBOX_ROOT, { recursive: true });
  let probe = resolved;
  while (!fs.existsSync(probe)) {
    probe = path.dirname(probe);
  }
  const real = fs.realpathSync(probe);
  if (real !== SANDBOX_ROOT && !real.startsWith(SANDBOX_ROOT + path.sep)) {
    throw new Error(`sandbox HOME resolves outside ${SANDBOX_ROOT}: ${real}`);
  }
  if (realHome && (real === realHome || real.startsWith(realHome + path.sep))) {
    throw new Error(`sandbox HOME resolves into the real HOME: ${real}`);
  }
  if (fs.existsSync(resolved) && fs.lstatSync(resolved).isSymbolicLink()) {
    throw new Error(`refusing symlinked sandbox HOME: ${resolved}`);
  }
  return resolved;
};

const prepareHome = (homeDir) => {
  homeDir = assertSandboxHome(homeDir);
  fs.rmSync(homeDir, { recursive: true, force: true });
  const configDir = path.join(homeDir, ".config", "envkey");
  fs.mkdirSync(configDir, { recursive: true });
  for (const name of [
    "envkey-file-store.json",
    "envkey-keystore-fallback.json",
  ]) {
    fs.copyFileSync(
      path.join(STATE_DIR, name),
      path.join(configDir, name)
    );
  }
  return configDir;
};

const coreEnv = (homeDir) => ({
  ...process.env,
  HOME: homeDir,
  XDG_CONFIG_HOME: path.join(homeDir, ".config"),
  XDG_DATA_HOME: path.join(homeDir, ".local", "share"),
  WORKER_PATH: path.join(REPO, "public/app/core/build/worker.js"),
  ENVKEY_CLOUD_PROD_HOST: "localdev-community.envkey.com:2999",
  NODE_EXTRA_CA_CERTS:
    process.env.NODE_EXTRA_CA_CERTS ||
    path.join(process.env.HOME || "", ".local/share/mkcert/rootCA.pem"),
  SSL_CERT_FILE:
    process.env.SSL_CERT_FILE ||
    path.join(process.env.HOME || "", ".local/share/mkcert/rootCA.pem"),
  NO_TTY: "1",
  NO_COLOR: "1",
  TERM: "dumb",
});

const waitAlive = async (timeoutMs = 60000) => {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    try {
      const res = await fetch(`http://127.0.0.1:${STATUS_PORT}/alive`, {
        signal: AbortSignal.timeout(1000),
      });
      const body = await res.json();
      if (res.ok && body.cliVersion) {
        return body.cliVersion;
      }
    } catch (err) {}
    await sleep(200);
  }
  throw new Error("core process did not become alive");
};

const startCore = async ({ kind, homeDir, goBin, logFile }) => {
  const env = coreEnv(homeDir);
  let child;
  if (kind == "ts") {
    const log = fs.openSync(logFile, "w");
    child = spawn(
      "node",
      [path.join(REPO, "public/app/client/cli-ts/build/envkey-core.js")],
      { env, stdio: ["ignore", log, log], detached: true }
    );
    child.unref();
    // The TS core refreshes the signed-in session in the background after it
    // starts listening. Wait for that initial refresh to settle so the UI
    // trace's REFRESH_SESSION dispatch is not merged into the startup one.
    await waitAlive();
    await sleep(3000);
    return child.pid;
  }
  if (kind == "go") {
    if (!goBin) {
      throw new Error("--go-bin is required for --core go");
    }
    const log = fs.openSync(logFile, "w");
    // `core serve` is the hidden daemon entrypoint (task 4.1).
    child = spawn(goBin, ["core", "serve"], {
      env,
      stdio: ["ignore", log, log],
      detached: true,
    });
    child.unref();
    await waitAlive();
    return child.pid;
  }
  throw new Error(`unknown core kind ${kind}`);
};

const stopCore = async (homeDir) => {
  try {
    await fetch(`http://127.0.0.1:${DEFAULT_PORT}/stop`, {
      signal: AbortSignal.timeout(2000),
    });
  } catch (err) {}
  const start = Date.now();
  while (Date.now() - start < 7000) {
    if (!(await portBusy(DEFAULT_PORT))) {
      return;
    }
    await sleep(100);
  }
  throw new Error("core process did not stop");
};

const replay = async ({ kind, goBin, outDir, homeDir, traceFile }) => {
  homeDir = assertSandboxHome(homeDir);
  await assertPortsFree();
  await restoreDbSnapshot();
  const configDir = prepareHome(homeDir);
  fs.mkdirSync(outDir, { recursive: true });
  const logFile = path.join(outDir, "core.log");
  const actualFile = path.join(outDir, "actual.jsonl");

  const deviceState = require("./device_state").loadDeviceState(homeDir, configDir);
  const token = encryptedAuthToken(deviceState.auth);

  const steps = readJsonl(
    traceFile || path.join(FIXTURES_DIR, "http-trace.jsonl")
  );
  const rows = [];
  let pid;
  try {
    pid = await startCore({ kind, homeDir, goBin, logFile });
    for (const step of steps) {
      const headers = {
        "User-Agent": `EnvKey-Client|envk|${token}`,
      };
      let res;
      if (step.method == "GET") {
        res = await fetch(`http://127.0.0.1:${DEFAULT_PORT}${step.url}`, {
          headers,
        });
      } else {
        headers["Content-Type"] = "application/json";
        res = await fetch(`http://127.0.0.1:${DEFAULT_PORT}${step.url}`, {
          method: "POST",
          headers,
          body: step.requestBody,
        });
      }
      const text = await res.text();
      let body;
      try {
        body = JSON.parse(text);
      } catch (err) {
        body = text;
      }
      rows.push({
        step: step.step,
        method: step.method,
        url: step.url,
        requestBody: step.requestBody,
        status: res.status,
        responseBody: body,
      });
      fs.writeFileSync(
        actualFile,
        rows.map((r) => JSON.stringify(r)).join("\n") + "\n"
      );
    }
  } finally {
    if (pid) {
      try {
        await stopCore(homeDir);
      } catch (err) {
        // best-effort; the caller reports a failed stop separately
        fs.appendFileSync(logFile, `\nstop error: ${err.message}\n`);
      }
    }
  }
  return actualFile;
};

module.exports = {
  DEFAULT_PORT,
  FIXTURES_DIR,
  SANDBOX_ROOT,
  STATE_DIR,
  assertPortsFree,
  assertSandboxHome,
  prepareHome,
  replay,
  restoreDbSnapshot,
  startCore,
  stopCore,
  waitAlive,
};
