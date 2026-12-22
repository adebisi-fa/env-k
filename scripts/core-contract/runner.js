#!/usr/bin/env node
// Core-contract scenario runner. Speaks the core process public HTTP surface
// directly, so the same scenario file drives the frozen TS core and the Go core.
const fs = require("fs");
const path = require("path");
const { spawnSync } = require("child_process");
const WebSocket = require("ws");
const { authHeaders } = require("./lib/auth");

const args = process.argv.slice(2);
const opt = (name, fallback) => {
  const i = args.indexOf(`--${name}`);
  return i >= 0 && args[i + 1] ? args[i + 1] : fallback;
};
const has = (name) => args.includes(`--${name}`);

if (has("help")) {
  console.log(`usage: runner.js --scenario FILE --home DIR --out FILE [options]

  --core-url URL      default http://127.0.0.1:19047
  --auth MODE         ua (default) | bearer
  --home DIR          sandbox HOME containing .config/envkey
  --scenario FILE     scenario json (repeatable)
  --out FILE          transcript destination
  --state-out FILE    optional raw /state snapshot destination
  --fetch-helper FILE contract-fetch binary (shared parser)
  --ws-url URL        optional core WebSocket push channel
  --client-id ID      default core-contract
  --list              print scenario names and exit`);
  process.exit(0);
}

const home = opt("home", process.env.HOME);
const coreUrl = opt("core-url", "http://127.0.0.1:19047").replace(/\/$/, "");
const authMode = opt("auth", "ua");
const clientId = opt("client-id", "core-contract");
const out = opt("out", path.join(process.cwd(), "transcript.json"));
const stateOut = opt("state-out", "");
const fetchHelper = opt("fetch-helper", path.join(__dirname, ".state", "fetch-oracle"));
const wsUrl = opt("ws-url", "");
const seedUrl = opt("seed-url", "http://localdev-community.envkey.com:19200");
const scenarioPaths = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === "--scenario" && args[i + 1]) scenarioPaths.push(args[i + 1]);
}

const headers = () => ({
  "content-type": "application/json",
  ...authHeaders(home, authMode),
});

const getState = async (accountId = "") => {
  const query = new URLSearchParams({ clientId });
  if (accountId) query.set("accountIdOrCliKey", accountId);
  const res = await fetch(`${coreUrl}/state?${query.toString()}`, {
    headers: headers(),
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`GET /state ${res.status}: ${text}`);
  return JSON.parse(text);
};

const dispatch = async (action, payload, accountId) => {
  const body = {
    action: { type: action, payload },
    context: {
      client: { clientName: "cli", clientVersion: "2.5.0" },
      accountIdOrCliKey: accountId,
      clientId,
    },
  };
  const res = await fetch(`${coreUrl}/action`, {
    method: "POST",
    headers: headers(),
    body: JSON.stringify(body),
  });
  const text = await res.text();
  let parsed;
  try {
    parsed = JSON.parse(text);
  } catch (err) {
    parsed = { parseError: text };
  }
  return { status: res.status, body: parsed };
};

const accountIdOf = (state) =>
  state.defaultAccountId ??
  Object.keys(state.orgUserAccounts ?? {})[0] ??
  "";

const graphOf = (state, accountId) =>
  state.graph ??
  state.orgUserAccounts?.[accountId]?.graph ??
  state.accountStates?.[accountId]?.graph ??
  {};

const envsOf = (state, accountId) =>
  state.envs ??
  state.orgUserAccounts?.[accountId]?.envs ??
  state.accountStates?.[accountId]?.envs ??
  {};

const envName = (graph, env) => {
  const role = graph[env.environmentRoleId];
  if (env.isSub) return `${env.subName}`;
  return role?.defaultName ?? role?.name ?? env.name ?? env.id;
};

const findApp = (graph, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) => o.type === "app" && String(o.name).toLowerCase() === wanted
  );
};

const findBlock = (graph, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) => o.type === "block" && String(o.name ?? "").toLowerCase() === wanted
  );
};

const findAppBlock = (graph, appId, blockId) =>
  Object.values(graph).find(
    (o) => o.type === "appBlock" && o.appId === appId && o.blockId === blockId
  );

const findDevice = (graph, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) =>
      o.type === "orgUserDevice" &&
      String(o.name ?? "").toLowerCase() === wanted
  );
};

const findServer = (graph, appId, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) =>
      o.type === "server" &&
      o.appId === appId &&
      String(o.name ?? "").toLowerCase() === wanted
  );
};

const findEnvRole = (graph, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) =>
      o.type === "environmentRole" &&
      String(o.defaultName ?? o.name ?? "").toLowerCase() === wanted
  );
};

const findEnv = (graph, appId, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) =>
      o.type === "environment" &&
      o.envParentId === appId &&
      !o.isSub &&
      String(envName(graph, o)).toLowerCase() === wanted
  );
};

const resolveContext = (state, accountId, target = {}) => {
  const graph = graphOf(state, accountId);
  const app = findApp(graph, target.appName ?? "parity-app");
  if (!app) {
    const apps = Object.values(graph)
      .filter((o) => o.type === "app")
      .map((o) => o.name);
    throw new Error(
      `app not found: ${target.appName ?? "parity-app"} (available: ${apps.join(", ") || "none"}; graph keys: ${Object.keys(graph).length})`
    );
  }
  const env = findEnv(graph, app.id, target.environmentName ?? "development");
  if (!env) {
    throw new Error(
      `environment not found: ${target.environmentName ?? "development"}`
    );
  }
  const base = target.baseEnvironmentName
    ? findEnv(graph, app.id, target.baseEnvironmentName)
    : undefined;
  const localKey = target.localKeyName
    ? findLocalKey(graph, target.localKeyName)
    : undefined;
  const newServer = target.newServerName
    ? findServer(graph, app.id, target.newServerName)
    : undefined;
  const revokeDevice = target.revokeDeviceName
    ? findDevice(graph, target.revokeDeviceName)
    : undefined;
  const envRole = target.environmentRoleName
    ? findEnvRole(graph, target.environmentRoleName)
    : undefined;
  let newEnv;
  if (envRole) {
    newEnv = Object.values(graph)
      .filter(
        (o) =>
          o.type === "environment" &&
          o.envParentId === app.id &&
          o.environmentRoleId === envRole.id
      )
      .sort((a, b) => (a.createdAt ?? 0) - (b.createdAt ?? 0))
      .at(-1);
  }
  const appRoleEnvironmentRoles = {};
  for (const obj of Object.values(graph)) {
    if (obj.type === "appRole" && !obj.hasFullEnvironmentPermissions) {
      appRoleEnvironmentRoles[obj.id] = ["read", "read_meta", "read_inherits", "read_history"];
    }
  }
  const newApp = target.newAppName ? findApp(graph, target.newAppName) : undefined;
  const block = target.blockName ? findBlock(graph, target.blockName) : undefined;
  const appBlock = block ? findAppBlock(graph, app.id, block.id) : undefined;
  const blockEnv = block
    ? Object.values(graph).find(
        (o) =>
          o.type === "environment" &&
          o.envParentId === block.id &&
          !o.isSub &&
          o.environmentRoleId === env.environmentRoleId
      )
    : undefined;
  return {
    appId: app.id,
    envId: env.id,
    envParentId: env.envParentId,
    variable: target.variable ?? "CORE_CONTRACT_PROBE",
    userId: accountId,
    localsId: `${app.id}|${accountId}`,
    baseEnvId: base?.id ?? "",
    localKeyId: localKey?.id ?? "",
    blockId: block?.id ?? "",
    appBlockId: appBlock?.id ?? "",
    blockEnvId: blockEnv?.id ?? "",
    environmentRoleId: envRole?.id ?? "",
    newEnvId: newEnv?.id ?? "",
    appRoleEnvironmentRoles,
    newAppId: newApp?.id ?? "",
    newServerId: newServer?.id ?? "",
    newDeviceId: "",
    revokeDeviceId: revokeDevice?.id ?? "",
    deviceEmailToken: "",
    deviceEncryptionToken: "",
    deviceGrantIdentityHash: "",
  };
};

// Replace context-derived ids in recorded payloads with stable tokens. The
// same payload is sent with real ids; only the transcript is scrubbed.
const scrubContext = (value, ctx) => {
  if (typeof value === "string") {
    for (const [key, id] of Object.entries(ctx)) {
      if (typeof id === "string" && id && value === id) return `<ctx:${key}>`;
    }
    return value;
  }
  if (Array.isArray(value)) return value.map((v) => scrubContext(v, ctx));
  if (value && typeof value === "object") {
    const out = {};
    for (const [k, v] of Object.entries(value)) out[k] = scrubContext(v, ctx);
    return out;
  }
  return value;
};

const substitute = (value, ctx) => {
  if (typeof value === "string") {
    const whole = value.match(/^\{\{(\w+)\}\}$/);
    if (whole) return ctx[whole[1]] !== undefined ? ctx[whole[1]] : value;
    return value.replace(/\{\{(\w+)\}\}/g, (_, key) =>
      ctx[key] !== undefined ? String(ctx[key]) : `{{${key}}}`
    );
  }
  if (Array.isArray(value)) return value.map((v) => substitute(v, ctx));
  if (value && typeof value === "object") {
    const out = {};
    for (const [k, v] of Object.entries(value)) out[k] = substitute(v, ctx);
    return out;
  }
  return value;
};

const getPath = (root, dotted) => {
  let current = root;
  for (const part of dotted.replace(/\[(\d+)\]/g, ".$1").split(".")) {
    if (current == null) return undefined;
    current = current[part];
  }
  return current;
};

const projectState = (state, accountId, focusEnvIds = []) => {
  const account = state.orgUserAccounts?.[accountId] ?? {};
  const allEnvs = envsOf(state, accountId);
  // Only compare envs this scenario touched. Unrelated cached parents differ
  // by how much each core had fetched before the scenario ran.
  const envs = {};
  for (const [composite, entry] of Object.entries(allEnvs)) {
    const parts = composite.split("||");
    const isOverride = parts.length === 3 && parts[1] === "env";
    if (isOverride && !focusEnvIds.includes(parts[2])) continue;
    // Empty override caches are not state; only compare actual overrides.
    if (isOverride && Object.keys(entry?.env ?? {}).length === 0) continue;
    if (
      focusEnvIds.length === 0 ||
      focusEnvIds.some(
        (id) => composite === id || composite.startsWith(`${id}||`)
      )
    ) {
      envs[composite] = entry;
    }
  }
  return {
    graph: graphOf(state, accountId),
    envs,
    changesets: account.changesets ?? state.changesets ?? {},
    pendingEnvUpdates: account.pendingEnvUpdates ?? [],
  };
};

const findLocalKey = (graph, name) => {
  const wanted = String(name).toLowerCase();
  return Object.values(graph).find(
    (o) => o.type === "localKey" && String(o.name ?? "").toLowerCase() === wanted
  );
};

const generatedEnvkeyFor = (state, keyableParentId) => {
  const direct = state.generatedEnvkeys?.[keyableParentId];
  if (direct?.envkeyIdPart) return direct;
  for (const value of Object.values(state.generatedEnvkeys ?? {})) {
    if (value?.keyableParentId === keyableParentId && value.envkeyIdPart) return value;
  }
  return undefined;
};

const fetchEnvkey = async (state, accountId, step) => {
  const graph = graphOf(state, accountId);
  const kp = findLocalKey(graph, step.keyableParentName);
  if (!kp) throw new Error(`local key not found: ${step.keyableParentName}`);
  const generated = generatedEnvkeyFor(state, kp.id);
  if (!generated) throw new Error(`no generated envkey for local key ${kp.name}`);
  const account = state.orgUserAccounts?.[accountId] ?? {};
  const host = String(account.hostUrl ?? "").replace(/^https?:\/\//, "");
  if (!host) throw new Error("account has no hostUrl");
  const url = `https://${host}/fetch?fetchServiceVersion=3&envkeyIdPart=${encodeURIComponent(generated.envkeyIdPart)}`;
  const res = await fetch(url);
  const body = await res.text();
  if (!res.ok) throw new Error(`/fetch ${res.status}: ${body}`);
  const parsed = spawnSync(fetchHelper, [generated.encryptionKey], {
    input: body,
    encoding: "utf8",
  });
  if (parsed.status !== 0) {
    throw new Error(`contract-fetch failed: ${parsed.stderr || parsed.stdout}`);
  }
  return JSON.parse(parsed.stdout);
};

const main = async () => {
  if (scenarioPaths.length === 0) throw new Error("pass --scenario FILE");
  const scenarios = scenarioPaths.map((file) => {
    const scenario = JSON.parse(fs.readFileSync(file, "utf8"));
    scenario.file = path.relative(process.cwd(), file);
    return scenario;
  });
  if (has("list")) {
    for (const scenario of scenarios) console.log(scenario.name);
    return;
  }

  const wsFrames = [];
  let socket = null;
  if (wsUrl) {
    socket = new WebSocket(wsUrl, { headers: authHeaders(home, authMode) });
    await new Promise((resolve, reject) => {
      socket.once("open", resolve);
      socket.once("error", reject);
    });
    socket.on("message", (data) => {
      const raw = data.toString();
      try {
        wsFrames.push(JSON.parse(raw));
      } catch (err) {
        wsFrames.push({ raw });
      }
    });
  }

  const transcripts = [];
  for (const scenario of scenarios) {
    let state = await getState();
    const accountId = accountIdOf(state);
    if (!accountId) throw new Error("sandbox core has no signed-in account");
    state = await getState(accountId);
    if (Object.keys(graphOf(state, accountId)).length === 0) {
      // accept-invite stores auth but not the graph; the desktop UI refreshes
      // the session before the first render.
      const refreshed = await dispatch("envkey/client/REFRESH_SESSION", { omitGraphUpdatedAt: true }, accountId);
      if (refreshed.body?.success !== true) {
        throw new Error(`REFRESH_SESSION failed: ${JSON.stringify(refreshed.body)}`);
      }
      state = await getState(accountId);
    }
    const ctx = resolveContext(state, accountId, scenario.target);
    const steps = [];
    let failed = null;

    for (const [index, step] of (scenario.steps ?? []).entries()) {
      if (step.fetchDeviceToken) {
        const identityHash = ctx.deviceGrantIdentityHash;
        if (!identityHash) throw new Error("device grant identity hash is empty");
        const res = await fetch(
          `${seedUrl}/device-token?identityHash=${encodeURIComponent(identityHash)}`
        );
        if (!res.ok) {
          throw new Error(`token sidecar ${res.status}: ${await res.text()}`);
        }
        ctx.deviceEmailToken = (await res.json()).emailToken;
        steps.push({ index, action: "fetch-device-token" });
        continue;
      }
      if (step.fetchEnvkey) {
        state = await getState(accountId);
        const env = await fetchEnvkey(state, accountId, {
          keyableParentName: substitute(step.fetchEnvkey.keyableParentName ?? "", ctx),
        });
        steps.push({ index, action: "fetch-envkey", fetchEnv: env });
        continue;
      }
      const payload = substitute(step.payload ?? {}, ctx);
      const recordedPayload = scrubContext(payload, ctx);
      const result = await dispatch(step.action, payload, accountId);
      if (
        step.action === "envkey/client/ACCEPT_DEVICE_GRANT" &&
        scenario.target.newDeviceName
      ) {
        state = await getState(accountId);
        const device = Object.values(graphOf(state, accountId)).find(
          (o) =>
            o.type === "orgUserDevice" &&
            String(o.name ?? "") === scenario.target.newDeviceName
        );
        if (!device) {
          throw new Error(
            `accepted device not found: ${scenario.target.newDeviceName}`
          );
        }
        ctx.newDeviceId = device.id;
      }
      if (step.action === "envkey/client/APPROVE_DEVICES") {
        state = await getState(accountId);
        const grant = (state.generatedDeviceGrants ?? []).at(-1);
        ctx.deviceEncryptionToken = grant
          ? `${grant.identityHash}_${grant.encryptionKey}`
          : "";
        ctx.deviceGrantIdentityHash = grant?.identityHash ?? "";
      }
      if (
        [
          "envkey/client/CREATE_LOCAL_KEY",
          "envkey/client/CREATE_SERVER",
          "envkey/client/CREATE_APP",
          "envkey/client/CONNECT_BLOCKS",
          "envkey/api/DISCONNECT_BLOCK",
          "envkey/client/RBAC_CREATE_ENVIRONMENT_ROLE",
          "envkey/api/CREATE_ENVIRONMENT",
          "envkey/api/DELETE_ENVIRONMENT",
        ].includes(step.action)
      ) {
        state = await getState(accountId);
        // New local-key and app-block ids only exist after the action.
        Object.assign(ctx, resolveContext(state, accountId, scenario.target));
      }
      steps.push({ index, action: step.action, payload: recordedPayload, result });
      const success = result.body?.success === true;
      if (step.expectSuccess === true && !success) {
        failed = `step ${index} ${step.action} failed: ${JSON.stringify(result.body)}`;
        break;
      }
      if (step.expectSuccess === false && success) {
        failed = `step ${index} ${step.action} unexpectedly succeeded`;
        break;
      }
    }

    const after = await getState(accountId);
    const focusEnvIds = (scenario.focusEnvIds ?? ["{{envId}}", "{{baseEnvId}}", "{{localsId}}"])
      .map((value) => substitute(value, ctx))
      .filter(Boolean);
    const projection = projectState(after, accountId, focusEnvIds);
    const assertionRoot = { state: projection, steps };
    for (const assertion of scenario.asserts ?? []) {
      const assertionPath = substitute(assertion.path, ctx);
      const value = getPath(assertionRoot, assertionPath);
      if (assertion.absent === true && value !== undefined) {
        failed = `assertion ${assertionPath}: expected absent, got ${JSON.stringify(value)}`;
        break;
      }
      if (assertion.present === true && value === undefined) {
        failed = `assertion ${assertionPath}: expected present`;
        break;
      }
      if ("equals" in assertion && JSON.stringify(value) !== JSON.stringify(assertion.equals)) {
        failed = `assertion ${assertionPath}: expected ${JSON.stringify(assertion.equals)}, got ${JSON.stringify(value)}`;
        break;
      }
    }

    transcripts.push({
      scenario: scenario.name,
      file: scenario.file,
      context: ctx,
      accountId,
      steps,
      state: projection,
      ok: failed === null,
      error: failed,
    });
  }

  if (stateOut) {
    const last = await getState(transcripts.at(-1)?.accountId ?? "");
    fs.mkdirSync(path.dirname(path.resolve(stateOut)), { recursive: true });
    fs.writeFileSync(stateOut, JSON.stringify(last, null, 2) + "\n");
  }
  if (socket) {
    await new Promise((resolve) => setTimeout(resolve, 150));
    socket.close();
  }
  fs.mkdirSync(path.dirname(path.resolve(out)), { recursive: true });
  fs.writeFileSync(
    out,
    JSON.stringify(
      {
        core: { url: coreUrl, auth: authMode },
        scenarios: transcripts,
        ws: wsFrames,
        ok: transcripts.every((t) => t.ok),
      },
      null,
      2
    ) + "\n"
  );
  for (const t of transcripts) {
    console.log(`${t.ok ? "ok" : "FAIL"} ${t.scenario}${t.error ? `: ${t.error}` : ""}`);
  }
  process.exit(transcripts.every((t) => t.ok) ? 0 : 1);
};

main().catch((err) => {
  console.error(err.stack || err.message);
  if (err.cause) console.error("cause:", err.cause);
  process.exit(2);
});
