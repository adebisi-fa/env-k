// envk parity harness — signed-payload recorder (runs inside the capture
// container, alongside record_signed_payloads.sh).
//
// Drives the frozen TS CLI 2.5.0 through the flows that build signed payloads:
//   - `servers create` -> GENERATE_KEY. That request carries BOTH signed
//     payload classes:
//       * payload.signedTrustedRoot       (access grant: RootTrustChain signed
//                                          by the generated keyable privkey)
//       * payload.encryptedByTrustChain   (config-update key set: UserTrustChain
//                                          signed by the device privkey; the
//                                          same signJson call UPDATE_ENVS uses)
//   - `envs set` + `envs commit` -> UPDATE_ENVS. Recorded as the config-update
//     envelope; TS 2.5.0 does not attach encryptedByTrustChain to a
//     pending-only commit (it reuses existing env keys, so no keyable parents
//     are wrapped).
//
// Raw artifacts only (stdout/stderr/exit code + the sandbox core auth state).
// The nginx request bodies are captured host-side by record_signed_payloads.sh;
// gen_signed_payloads.ts turns all of it into the committed Go fixture.
//
// Additive mode: separate from run_cases.js; capture/replay are untouched.
const { spawn, spawnSync } = require("child_process");
const fs = require("fs");
const path = require("path");
const crypto = require("crypto");
const nacl = require("/nm/tweetnacl");
const { encodeBase64, decodeUTF8 } = require("/nm/tweetnacl-util");

// The core process /state route authenticates a User-Agent token encrypted
// with the sandbox device key (same scheme as @core/lib/client_store).
const CORE_PROC_AUTH_TOKEN =
  "envkey-core-process-auth-34e710d499b12d3a0bdb7bf5b3b038ea";
const CORE_PROC_AGENT_NAME = "EnvKey-Client";

const coreProcToken = () => {
  const dir = path.join(process.env.HOME, ".config", "envkey");
  let deviceKey;
  for (const file of fs.readdirSync(dir)) {
    if (!file.endsWith(".json")) continue;
    const contents = fs.readFileSync(path.join(dir, file));
    let parsed;
    try {
      parsed = JSON.parse(contents.toString("utf8"));
    } catch (err) {
      // Conf-encrypted store: iv(16) ":" aes-256-cbc(JSON), key from the
      // constant in @core/lib/client_store/key_store (integrity only).
      const iv = contents.subarray(0, 16);
      const password = crypto.pbkdf2Sync(
        "7d359d90209b490b9771c3658543a06d",
        iv.toString(),
        10000,
        32,
        "sha512"
      );
      const decipher = crypto.createDecipheriv("aes-256-cbc", password, iv);
      parsed = JSON.parse(
        Buffer.concat([
          decipher.update(contents.subarray(17)),
          decipher.final(),
        ]).toString("utf8")
      );
    }
    if (parsed["root-device-key"]) deviceKey = parsed["root-device-key"];
  }
  if (!deviceKey || !deviceKey.auth) throw new Error("device key not found");
  const key = crypto.createHash("sha256").update(deviceKey.auth).digest();
  const nonce = nacl.randomBytes(24);
  const encrypted = nacl.secretbox(
    decodeUTF8(CORE_PROC_AUTH_TOKEN),
    nonce,
    key
  );
  return encodeBase64(
    decodeUTF8(
      JSON.stringify({
        data: encodeBase64(encrypted),
        nonce: encodeBase64(nonce),
      })
    )
  );
};

const CLI = ["node", "/cli/envkey-cli.js"];
const CORE = "/cli/envkey-core.js";
const HOST_UID = process.env.HOST_UID;
const HOST_GID = process.env.HOST_GID;
const OUT = "/out";
const RAW = path.join(OUT, "_signed_raw");
const CASE_TIMEOUT_MS = 90 * 1000;

const seed = JSON.parse(fs.readFileSync("/seed.json", "utf8"));

const alive = () =>
  fetch("http://localhost:19049/alive")
    .then((r) => r.text())
    .catch(() => false);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const runCli = (argv) => {
  const res = spawnSync(CLI[0], CLI.slice(1).concat(argv), {
    cwd: "/sandbox",
    input: "",
    env: process.env,
    timeout: CASE_TIMEOUT_MS,
    encoding: "buffer",
  });
  return {
    stdout: res.stdout ?? Buffer.alloc(0),
    stderr: res.stderr ?? Buffer.alloc(0),
    code: res.status === null ? -1 : res.status,
  };
};

const write = (file, data) => fs.writeFileSync(file, data);

const saveCase = (name, argv, res) => {
  const dir = path.join(RAW, name);
  fs.mkdirSync(dir, { recursive: true });
  write(path.join(dir, "argv.json"), JSON.stringify(argv, null, 2) + "\n");
  write(path.join(dir, "stdout.txt"), res.stdout);
  write(path.join(dir, "stderr.txt"), res.stderr);
  write(path.join(dir, "exit-code"), String(res.code));
  console.log(`${name}: exit=${res.code} out=${res.stdout.length}B err=${res.stderr.length}B`);
};

// The core /state RPC exposes the CLI session's decrypted auth (including the
// device privkey) once the User-Agent token is valid.
const fetchAccountAuth = async () => {
  const proc = await fetch(
    "http://localhost:19047/state?clientId=signed-payload-recorder",
    {
      headers: {
        "user-agent": `${CORE_PROC_AGENT_NAME}|Node|${coreProcToken()}`,
      },
    }
  ).then((r) => r.json());
  const accountId =
    proc.defaultAccountId ?? Object.keys(proc.orgUserAccounts ?? {})[0];
  if (!accountId) throw new Error("core state has no org user account");
  return { accountId, orgUserAccounts: proc.orgUserAccounts };
};

const dispatchCoreAction = async (action, accountId) => {
  const res = await fetch("http://localhost:19047/action", {
    method: "POST",
    headers: {
      "content-type": "application/json",
      "user-agent": `${CORE_PROC_AGENT_NAME}|Node|${coreProcToken()}`,
    },
    body: JSON.stringify({
      action,
      context: {
        client: { clientName: "cli", clientVersion: "2.5.0" },
        accountIdOrCliKey: accountId,
        clientId: "signed-payload-recorder",
        hostUrl: seed.hostUrl,
      },
    }),
  }).then((r) => r.json());
  if (!res.success) {
    throw new Error(`core action failed: ${JSON.stringify(res)}`);
  }
  return res;
};

const main = async () => {
  if (!HOST_UID || !HOST_GID) {
    console.error("HOST_UID and HOST_GID are required (output ownership)");
    process.exit(1);
  }

  const stage = process.argv[2] ?? "setup";
  if (!["setup", "write"].includes(stage)) {
    console.error(`unknown stage: ${stage}`);
    process.exit(2);
  }

  if (stage === "setup") {
    fs.rmSync(RAW, { recursive: true, force: true });
    fs.mkdirSync(RAW, { recursive: true });
  }
  fs.mkdirSync(process.env.HOME, { recursive: true });
  if (!fs.existsSync(path.join(process.env.HOME, ".bashrc"))) {
    write(path.join(process.env.HOME, ".bashrc"), "");
  }

  let version = await alive();
  if (!version && stage === "write") {
    console.error("core process is not running; run the setup stage first");
    process.exit(1);
  }
  if (!version) {
    const core = spawn("node", [CORE], { stdio: "ignore", detached: true });
    core.unref();
    for (let i = 0; i < 60 && !version; i++) {
      version = await alive();
      if (!version) await sleep(1000);
    }
    if (!version) {
      console.error("core process did not come up");
      process.exit(1);
    }
  }
  console.log("core alive:", version);

  if (stage === "setup") {
    const setup = runCli([
      "accounts", "accept-invite",
      "--invite-token", seed.inviteToken,
      "--encryption-token", seed.encryptionToken,
      "--name", "parity-device",
    ]);
    saveCase("00-accept-invite", ["accounts", "accept-invite"], setup);
    if (setup.code !== 0) {
      console.error("accept-invite failed:", setup.stdout.toString(), setup.stderr.toString());
      process.exit(1);
    }

    // Save the device auth before the flow: the config-update signed payload is
    // signed with this device privkey.
    write(
      path.join(RAW, "core-auth.json"),
      JSON.stringify(await fetchAccountAuth(), null, 2) + "\n"
    );

    // Access grant (GENERATE_KEY): a branch + a server keyable on it. The key
    // set attached to GENERATE_KEY also signs the device trust chain.
    const branchArgv = [
      "branch", "create", seed.appName, "development", "signed-branch",
    ];
    saveCase("01-branch-create", branchArgv, runCli(branchArgv));
    const serverArgv = [
      "servers", "create", seed.appName, "development", "parity-signed-server",
      "--branch", "signed-branch",
    ];
    saveCase("02-servers-create", serverArgv, runCli(serverArgv));

    // Leave the core running: the host removes the branch env key from the
    // synthetic DB between stages so the next commit regenerates it and wraps
    // it for the keyable parent (the UPDATE_ENVS signed-payload path).
  } else {
    // Drop the cached branch env key the API no longer has (the host deleted
    // it between stages). CLEAR_CACHED is the core's own cache action; the
    // commit then fetches envs and must regenerate the missing key.
    const auth = JSON.parse(
      fs.readFileSync(path.join(RAW, "core-auth.json"), "utf8")
    );
    await dispatchCoreAction(
      { type: "envkey/client/CLEAR_CACHED" },
      auth.accountId
    );

    const setArgv = [
      "envs", "set", seed.appName, "development",
      "PARITY_SIGNED_KEY=parity-signed-value",
      "--branch", "signed-branch",
    ];
    saveCase("03-envs-set", setArgv, runCli(setArgv));
    const commitArgv = ["envs", "commit", seed.appName, "signed-branch", "--json"];
    saveCase("04-envs-commit", commitArgv, runCli(commitArgv));

    spawnSync(CLI[0], CLI.slice(1).concat(["core", "stop"]), {
      encoding: "buffer",
      timeout: 30000,
    });
  }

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
