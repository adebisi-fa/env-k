// envk parity harness — runs inside the capture/replay container (node:24).
//
// Starts the sandbox core process, signs the sandbox device in with the seeded
// invite, then executes cases and writes raw captures to /out/_raw/.
// Normalization happens host-side (normalize.js).
//
// Modes:
//   node run_cases.js             capture: cases from /parity/cases.json, in file order
//   node run_cases.js --replay    replay:  cases from /fixtures/manifest.json +
//                                 each /fixtures/<group>/<case>/spec.json, in
//                                 manifest order (the documented replay contract)
//
// spec.json is fully resolved (no placeholders): a Go harness can execute it
// mechanically. {{seed.*}} substitution happens against /seed.json at capture
// time; {{workdir}} resolves per case.
//
// Candidate CLI entrypoint (Go port): PARITY_CLI is a JSON array
// [executable, ...leadingArgs]. Default = the TS CLI self-check:
// ["node", "/cli/envkey-cli.js"]. replay.sh mounts a host binary and sets this;
// every case argv is appended after the leading args. Exit-code semantics are
// unchanged. The core process stays the TS bundle (the parity stack contract).
//
// HOST_UID/HOST_GID are required: the container runs as root and must hand the
// /out tree to the host-side normalizer/diff (CI runners are not UID 1000).
//
// Cases with skipStderr: true are known-error fixtures: only exit code + stdout
// are compared (see README "Known TS-2.5.0 / community-API quirks").
const { spawn, spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");
const {
  parseList,
  buildSelection,
  validateSetupCases,
  selectionCount,
} = require("./selection.js");

const DEFAULT_CLI = ["node", "/cli/envkey-cli.js"];
// The oracle CLI prepares sandbox state: accept-invite (until the write
// clusters port it) and `--setup-cases` prerequisites from unported groups.
// The candidate only runs the selected, compared cases.
const SETUP_CLI = ["node", "/cli/envkey-cli.js"];

const parseCliEntrypoint = () => {
  const raw = process.env.PARITY_CLI;
  if (!raw) return DEFAULT_CLI;
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`PARITY_CLI is not JSON: ${raw}`);
  }
  if (
    !Array.isArray(parsed) ||
    parsed.length === 0 ||
    parsed.some((part) => typeof part !== "string" || part === "")
  ) {
    throw new Error(
      `PARITY_CLI must be a non-empty JSON array of strings: ${raw}`
    );
  }
  return parsed;
};

const CLI_ENTRYPOINT = parseCliEntrypoint();
const CLI = CLI_ENTRYPOINT[0];
const CLI_LEAD_ARGS = CLI_ENTRYPOINT.slice(1);

const parseFilter = () => {
  const raw = process.env.PARITY_FILTER;
  if (!raw) return null;
  let filter;
  try {
    filter = JSON.parse(raw);
  } catch (err) {
    throw new Error(`PARITY_FILTER is not JSON: ${raw}`);
  }
  return {
    groups: filter.groups || [],
    cases: filter.cases || [],
    setupCases: filter.setupCases || [],
  };
};
const CORE = "/cli/envkey-core.js";
const HOST_UID = process.env.HOST_UID;
const HOST_GID = process.env.HOST_GID;
const OUT = "/out";
const RAW = path.join(OUT, "_raw");
const CASE_TIMEOUT_MS = 90 * 1000;
const MODE = process.argv.includes("--replay") ? "replay" : "capture";

const seed = JSON.parse(fs.readFileSync("/seed.json", "utf8"));

const subst = (s, workdir) =>
  String(s)
    .replace(/\{\{seed\.(\w+)\}\}/g, (_, k) => seed[k])
    .replace(/\{\{workdir\}\}/g, workdir);

function loadCases() {
  if (MODE === "replay") {
    const manifest = JSON.parse(
      fs.readFileSync("/fixtures/manifest.json", "utf8")
    );
    return {
      groups: manifest.groups.map((g) => ({
        name: g.name,
        cases: g.cases.map((id) => {
          const spec = JSON.parse(
            fs.readFileSync(`/fixtures/${g.name}/${id}/spec.json`, "utf8")
          );
          return { ...spec, resolved: true };
        }),
      })),
    };
  }
  const cases = JSON.parse(fs.readFileSync("/parity/cases.json", "utf8"));
  return {
    groups: cases.groups.map((g) => ({
      name: g.name,
      cases: g.cases.map((c) => ({ ...c, resolved: false })),
    })),
  };
}

const alive = () =>
  fetch("http://localhost:19049/alive")
    .then((r) => r.text())
    .catch(() => false);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const runEntry = (entrypoint, argv, { cwd, stdin, env } = {}) => {
  // spawnSync with encoding:"buffer" rejects a string `input`; cases declare
  // stdin as a JSON string, so give the child bytes.
  const input =
    stdin === undefined
      ? Buffer.alloc(0)
      : Buffer.isBuffer(stdin)
        ? stdin
        : Buffer.from(stdin);
  const res = spawnSync(entrypoint[0], [...entrypoint.slice(1), ...argv], {
    cwd,
    input,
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

const runCli = (argv, opts) => runEntry(CLI_ENTRYPOINT, argv, opts);

const write = (file, data) => fs.writeFileSync(file, data);

const main = async () => {
  if (!HOST_UID || !HOST_GID) {
    console.error("HOST_UID and HOST_GID are required (output ownership)");
    process.exit(1);
  }
  fs.rmSync(RAW, { recursive: true, force: true });
  fs.mkdirSync(RAW, { recursive: true });
  console.log(`cli entrypoint: ${JSON.stringify(CLI_ENTRYPOINT)}`);
  // completion check needs a shell init file in the sandbox home
  fs.mkdirSync(process.env.HOME, { recursive: true });
  if (!fs.existsSync(path.join(process.env.HOME, ".bashrc"))) {
    write(path.join(process.env.HOME, ".bashrc"), "");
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

  // setup: sign the sandbox device into the seeded org as Org Owner.
  // Same command exists in fixtures/manifest.json#setup (replay contract).
  const setup = runEntry(SETUP_CLI, [
    "accounts", "accept-invite",
    "--invite-token", seed.inviteToken,
    "--encryption-token", seed.encryptionToken,
    "--name", "parity-device",
  ]);
  fs.mkdirSync(path.join(RAW, "_setup"), { recursive: true });
  write(path.join(RAW, "_setup", "accept-invite.stdout.txt"), setup.stdout);
  write(path.join(RAW, "_setup", "accept-invite.stderr.txt"), setup.stderr);
  write(path.join(RAW, "_setup", "accept-invite.exit-code"), String(setup.code));
  if (setup.code !== 0) {
    console.error("accept-invite failed:", setup.stdout.toString(), setup.stderr.toString());
    process.exit(1);
  }
  console.log("accept-invite ok");

  // Filtered runs: selected cases only, plus optional TS state prerequisites
  // from not-yet-ported clusters (never compared).
  const filter = parseFilter();
  let cases = loadCases();
  if (filter) {
    const manifest = JSON.parse(
      fs.readFileSync("/fixtures/manifest.json", "utf8")
    );
    const selection = buildSelection(manifest, filter);
    validateSetupCases(manifest, filter.setupCases);
    console.log(
      `filter: ${selectionCount(selection)} case(s) selected; TS setup cases: ` +
        (filter.setupCases.length ? filter.setupCases.join(", ") : "none")
    );
    for (const id of filter.setupCases) {
      const [groupName, caseId] = id.split("/");
      const spec = JSON.parse(
        fs.readFileSync(`/fixtures/${groupName}/${caseId}/spec.json`, "utf8")
      );
      const res = runEntry(SETUP_CLI, spec.argv, {
        cwd: spec.cwd ?? "/sandbox",
        stdin: spec.stdin,
        env: spec.env,
      });
      console.log(
        `setup case ${id}: exit=${res.code} out=${res.stdout.length}B err=${res.stderr.length}B`
      );
      if (res.code !== 0) {
        console.error(
          `setup case ${id} failed:`,
          res.stdout.toString(),
          res.stderr.toString()
        );
        process.exit(1);
      }
    }
    cases = { groups: selection.groups.map((g) => ({
      name: g.name,
      cases: g.cases.map((id) => {
        const spec = JSON.parse(
          fs.readFileSync(`/fixtures/${g.name}/${id}/spec.json`, "utf8")
        );
        return { ...spec, resolved: true };
      }),
    })) };
  }

  for (const group of cases.groups) {
    for (const c of group.cases) {
      // fixed deterministic workdir for cases needing a cwd
      const workdir = `/sandbox/work-${group.name}-${c.id}`;
      if (c.cwd) fs.mkdirSync(workdir, { recursive: true });
      const argv = c.resolved ? c.argv : c.argv.map((a) => subst(a, workdir));
      const cwd = c.cwd
        ? c.resolved
          ? c.cwd
          : subst(c.cwd, workdir)
        : "/sandbox";
      const artifacts = (c.artifacts ?? []).map((a) =>
        c.resolved ? a : subst(a, workdir)
      );

      const res = runCli(argv, { cwd, stdin: c.stdin, env: c.env });
      const dir = path.join(RAW, group.name, c.id);
      fs.mkdirSync(dir, { recursive: true });
      write(path.join(dir, "stdout.txt"), res.stdout);
      write(path.join(dir, "stderr.txt"), res.stderr);
      write(path.join(dir, "exit-code"), String(res.code));
      // resolved, replayable spec: no placeholders; artifacts are sandbox paths
      write(
        path.join(dir, "spec.json"),
        JSON.stringify(
          {
            group: group.name,
            id: c.id,
            argv,
            ...(c.stdin !== undefined ? { stdin: c.stdin } : {}),
            ...(c.env !== undefined ? { env: c.env } : {}),
            ...(c.cwd !== undefined ? { cwd } : {}),
            ...(artifacts.length ? { artifacts } : {}),
            ...(c.note ? { note: c.note } : {}),
            ...(c.skipStderr ? { skipStderr: true } : {}),
          },
          null,
          2
        ) + "\n"
      );
      // side-effect files (plaintext artifacts only; see README exclusions)
      for (const artifact of artifacts) {
        if (!fs.existsSync(artifact)) continue;
        const filesDir = path.join(dir, "files");
        fs.mkdirSync(filesDir, { recursive: true });
        fs.copyFileSync(artifact, path.join(filesDir, path.basename(artifact)));
      }
      console.log(
        `${group.name}/${c.id}: exit=${res.code} out=${res.stdout.length}B err=${res.stderr.length}B`
      );
    }
  }

  // stop sandbox core (oracle; the candidate may not implement core cmds yet)
  spawnSync(SETUP_CLI[0], [...SETUP_CLI.slice(1), "core", "stop"], {
    encoding: "buffer",
    timeout: 30000,
  });
  spawnSync("kill", ["-TERM", String(core.pid)]);
  // container runs as root; hand the output tree to the host user (CI runners
  // and dev machines differ; never assume UID 1000)
  const chown = spawnSync("chown", ["-R", `${HOST_UID}:${HOST_GID}`, "/out"]);
  if (chown.error || chown.status !== 0) {
    console.error(`chown /out to ${HOST_UID}:${HOST_GID} failed`, chown.error ?? "");
    process.exit(1);
  }
  process.exit(0);
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
