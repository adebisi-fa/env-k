// envk parity harness — runs inside the capture container (node:24).
// Starts the sandbox core process, signs the sandbox device in with the seeded
// invite, then executes every case from cases.json, writing raw captures to
// /out/_raw/<group>/<case-id>/. Normalization happens host-side (normalize.js).
const { spawn, spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");

const CLI = "/cli/envkey-cli.js";
const CORE = "/cli/envkey-core.js";
const OUT = "/out";
const RAW = path.join(OUT, "_raw");
const CASE_TIMEOUT_MS = 90 * 1000;

const seed = JSON.parse(fs.readFileSync("/seed.json", "utf8"));
const cases = JSON.parse(fs.readFileSync("/parity/cases.json", "utf8"));

const subst = (s) =>
  String(s)
    .replace(/\{\{seed\.(\w+)\}\}/g, (_, k) => seed[k])
    .replace(/\{\{workdir\}\}/g, "{{workdir}}");

const alive = () =>
  fetch("http://localhost:19049/alive")
    .then((r) => r.text())
    .catch(() => false);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const runCli = (argv, { cwd, stdin, env } = {}) => {
  const res = spawnSync("node", [CLI, ...argv], {
    cwd,
    input: stdin ?? "",
    env: { ...process.env, ...(env ?? {}) },
    timeout: CASE_TIMEOUT_MS,
    encoding: "buffer",
  });
  return {
    stdout: res.stdout ?? Buffer.alloc(0),
    stderr: res.stderr ?? Buffer.alloc(0),
    code: res.status === null ? -1 : res.status,
    signal: res.signal,
  };
};

const main = async () => {
  fs.rmSync(RAW, { recursive: true, force: true });
  fs.mkdirSync(RAW, { recursive: true });
  // completion check needs a shell init file in the sandbox home
  fs.mkdirSync(process.env.HOME, { recursive: true });
  for (const f of [".bashrc"]) {
    if (!fs.existsSync(path.join(process.env.HOME, f))) {
      fs.writeFileSync(path.join(process.env.HOME, f), "");
    }
  }

  // sandbox core process (fresh HOME -> fresh device key + file store)
  const core = spawn("node", [CORE], { stdio: "ignore", detached: true });
  core.unref();
  let version = false;
  for (let i = 0; i < 60 && !version; i++) {
    version = await alive();
    if (!version) await sleep(1000);
  }
  if (!version) {
    console.error("core process did not come up");
    process.exit(1);
  }
  console.log("core alive:", version);

  // setup: sign the sandbox device into the seeded org as Org Admin
  const setup = runCli([
    "accounts", "accept-invite",
    "--invite-token", seed.inviteToken,
    "--encryption-token", seed.encryptionToken,
    "--name", "parity-device",
  ]);
  fs.mkdirSync(path.join(RAW, "_setup"), { recursive: true });
  fs.writeFileSync(path.join(RAW, "_setup", "accept-invite.stdout.txt"), setup.stdout);
  fs.writeFileSync(path.join(RAW, "_setup", "accept-invite.stderr.txt"), setup.stderr);
  fs.writeFileSync(path.join(RAW, "_setup", "accept-invite.exit-code"), String(setup.code));
  if (setup.code !== 0) {
    console.error("accept-invite failed:", setup.stdout.toString(), setup.stderr.toString());
    process.exit(1);
  }
  console.log("accept-invite ok");

  for (const group of cases.groups) {
    for (const c of group.cases) {
      const argv = c.argv.map(subst);
      // fixed deterministic workdir for cases needing a cwd (init writes .envkey there)
      const cwd = c.cwd ? `/sandbox/work-${group.name}-${c.id}` : "/sandbox";
      if (c.cwd) fs.mkdirSync(cwd, { recursive: true });
      const res = runCli(argv, { cwd, stdin: c.stdin, env: c.env });
      const dir = path.join(RAW, group.name, c.id);
      fs.mkdirSync(dir, { recursive: true });
      fs.writeFileSync(path.join(dir, "stdout.txt"), res.stdout);
      fs.writeFileSync(path.join(dir, "stderr.txt"), res.stderr);
      fs.writeFileSync(path.join(dir, "exit-code"), String(res.code));
      fs.writeFileSync(
        path.join(dir, "spec.json"),
        JSON.stringify(
          {
            group: group.name,
            id: c.id,
            argv: c.argv,
            ...(c.stdin !== undefined ? { stdin: c.stdin } : {}),
            ...(c.env !== undefined ? { env: c.env } : {}),
            ...(c.cwd !== undefined ? { cwd: c.cwd } : {}),
          },
          null,
          2
        ) + "\n"
      );
      console.log(
        `${group.name}/${c.id}: exit=${res.code} out=${res.stdout.length}B err=${res.stderr.length}B`
      );
    }
  }

  // stop sandbox core
  spawnSync("node", [CLI, "core", "stop"], { encoding: "buffer", timeout: 30000 });
  spawnSync("kill", ["-TERM", String(core.pid)]);
  // container runs as root; hand the output tree to the host user
  spawnSync("chown", ["-R", "1000:1000", "/out"]);
  process.exit(0);
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
