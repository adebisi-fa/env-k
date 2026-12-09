// envk parity harness — IMPORT_ORG oracle scenario.
//
// Drives the REAL TS core engine (test_core) against the local community API:
//   1. register + seed a source org (apps, block, connected, envs incl. a sub
//      env, server, CLI user, invited user)
//   2. EXPORT_ORG -> encrypted archive file
//   3. register a target org (same device store)
//   4. DECRYPT_ORG_ARCHIVE + IMPORT_ORG into the target
//   5. snapshot the target org state (graph + envs + changesets) as JSON
//
// Output: scripts/parity/.state/org_import/{archive.json,key,target.json,trace.jsonl}
// Run:   scripts/parity/setup.sh (once) then
//        (cd public/app/tests && npx ts-node --transpile-only -r tsconfig-paths/register ../../scripts/parity/org_import.ts)
import "./seed_dotenv";
import fs from "fs";
import path from "path";
import * as R from "ramda";

import {
  dispatch,
  getState,
  setApiHost,
  getTestId,
} from "../../public/app/test_core/src/test_core";
import { getDefaultOrgSettings } from "@core/lib/client/defaults";
import {
  graphTypes,
  getEnvironmentsByEnvParentId,
} from "@core/lib/graph";
import { getActiveVerificationsWithEmail } from "@api_shared/models/email_verifications";
import { Api, Client, Model, Rbac } from "@core/types";

const hostUrl = process.env.DOMAIN;
if (!hostUrl) throw new Error("Missing DOMAIN from express .env");
setApiHost(hostUrl);
const communityAuth = process.env.COMMUNITY_AUTH_DEV_ONLY;
if (!communityAuth) throw new Error("Missing COMMUNITY_AUTH_DEV_ONLY");

const SRC_EMAIL = "org-import-src@parity.local";
const TGT_EMAIL = "org-import-tgt@parity.local";
const SRC_ORG = "Import Source Org";
const TGT_ORG = "Import Target Org";
const APP_NAME = "import-app";
const BLOCK_NAME = "import-block";
const SUB_NAME = "feature";
const SERVER_NAME = "import-server";
const CLI_NAME = "import-cli";
const USER_EMAIL = "org-import-user@parity.local";

const OUT_DIR = path.resolve(__dirname, ".state/org_import");
fs.mkdirSync(OUT_DIR, { recursive: true });

// Record the API trace (requests/responses) for payload-level fixtures.
const tracePath = path.join(OUT_DIR, "trace.jsonl");
fs.writeFileSync(tracePath, "");
const realFetch = global.fetch;
global.fetch = (async (...args: Parameters<typeof fetch>) => {
  const [input, init] = args;
  const url = typeof input === "string" ? input : input.url;
  const res = await realFetch(...args);
  try {
    if (url.endsWith("/action") && init?.body) {
      const body = JSON.parse(init.body as string);
      const cloned = res.clone();
      const text = await cloned.text();
      fs.appendFileSync(
        tracePath,
        JSON.stringify({ url, request: body, response: JSON.parse(text) }) + "\n"
      );
    }
  } catch (err) {
    // trace capture is best-effort
  }
  return res;
}) as typeof fetch;

// The standalone harness has no status worker; the real core process does.
const procWorker = require("@core_proc/proc_status_worker");
procWorker.sendMainToWorkerMessage = () => {};

const ok = (label: string, res: Client.DispatchResult) => {
  if (!res.success) {
    console.error(`${label} FAILED`, JSON.stringify(res.resultAction));
    process.exit(1);
  }
  console.log(`${label} ok`);
};

const register = async (
  store: Client.ReduxStore,
  email: string,
  orgName: string,
  deviceName: string
) => {
  let res = await dispatch(
    {
      type: Api.ActionType.CREATE_EMAIL_VERIFICATION,
      payload: { authType: "sign_up", email, communityAuth },
    },
    undefined
  );
  ok("CREATE_EMAIL_VERIFICATION", res);
  const [verification] = await getActiveVerificationsWithEmail(email, undefined);
  if (!verification) throw new Error(`no verification for ${email}`);

  res = await dispatch(
    {
      type: Client.ActionType.REGISTER,
      payload: {
        test: true,
        user: { firstName: "Import", lastName: "Owner", email },
        org: { name: orgName, settings: getDefaultOrgSettings() },
        device: { name: deviceName },
        provider: "email",
        emailVerificationToken: verification.token,
        hostType: "community",
        communityAuth,
      },
    },
    undefined
  );
  ok("REGISTER", res);
  const { userId } = (res.resultAction as any).payload as { userId: string };
  res = await dispatch(
    { type: Client.ActionType.APPROVE_DEVICES, payload: [{ granteeId: userId }] },
    userId,
    store
  );
  ok("APPROVE_DEVICES", res);
  return userId;
};

const main = async () => {
  const store = getTestId();

  // ---------------- source org ----------------
  const srcId = await register(store, SRC_EMAIL, SRC_ORG, "src-device");

  let res = await dispatch(
    { type: Client.ActionType.CREATE_APP, payload: { name: APP_NAME, settings: { autoCaps: true } } },
    srcId,
    store
  );
  ok("CREATE_APP", res);
  const app = R.last(
    R.sortBy(R.prop("createdAt"), graphTypes(res.state.graph).apps.filter(R.propEq("name", APP_NAME)))
  ) as Model.App;
  const envsByRoleName = R.indexBy(
    ({ environmentRoleId }) => (res.state.graph[environmentRoleId] as Rbac.EnvironmentRole).name,
    (getEnvironmentsByEnvParentId(res.state.graph)[app.id] ?? []).filter(R.complement(R.prop("isSub")))
  );
  const [development, staging, production] = R.props<string, Model.Environment>(
    ["Development", "Staging", "Production"],
    envsByRoleName
  );

  res = await dispatch(
    {
      type: Client.ActionType.CREATE_BLOCK,
      payload: { name: BLOCK_NAME, settings: { autoCaps: true } },
    },
    srcId,
    store
  );
  ok("CREATE_BLOCK", res);
  const block = R.last(
    R.sortBy(R.prop("createdAt"), graphTypes(res.state.graph).blocks.filter(R.propEq("name", BLOCK_NAME)))
  ) as Model.Block;
  res = await dispatch(
    { type: Client.ActionType.CONNECT_BLOCKS, payload: [{ blockId: block.id, appId: app.id, orderIndex: 0 }] },
    srcId,
    store
  );
  ok("CONNECT_BLOCKS", res);

  // Env data: import values + a key inherited into staging + commit, then a
  // sub environment inheriting development.
  res = await dispatch(
    {
      type: Client.ActionType.IMPORT_ENVIRONMENT,
      payload: {
        envParentId: app.id,
        environmentId: development.id,
        parsed: { IMPORT_KEY1: "value-1", IMPORT_KEY2: "value-2" },
      },
    },
    srcId,
    store
  );
  ok("IMPORT_ENVIRONMENT", res);
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_ENTRY_ROW,
      payload: {
        envParentId: app.id,
        entryKey: "IMPORT_KEY3",
        vals: {
          [development.id]: { val: "dev-3" },
          [staging.id]: { val: "staging-3" },
          [production.id]: { val: "prod-3" },
        },
      },
    },
    srcId,
    store
  );
  ok("CREATE_ENTRY_ROW", res);
  res = await dispatch(
    {
      type: Client.ActionType.UPDATE_ENTRY_VAL,
      payload: {
        envParentId: app.id,
        environmentId: staging.id,
        entryKey: "IMPORT_INHERITED",
        update: { inheritsEnvironmentId: development.id },
      },
    },
    srcId,
    store
  );
  ok("UPDATE_ENTRY_VAL", res);
  res = await dispatch(
    {
      type: Client.ActionType.COMMIT_ENVS,
      payload: {
        message: "import seed commit",
        pendingEnvironmentIds: [development.id, staging.id, production.id],
      },
    },
    srcId,
    store
  );
  ok("COMMIT_ENVS", res);
  res = await dispatch(
    {
      type: Api.ActionType.CREATE_ENVIRONMENT,
      payload: {
        envParentId: app.id,
        environmentRoleId: development.environmentRoleId,
        isSub: true,
        parentEnvironmentId: development.id,
        subName: SUB_NAME,
      },
    },
    srcId,
    store
  );
  ok("CREATE_ENVIRONMENT(sub)", res);

  // Server (auto-generates its envkey) + CLI user.
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_SERVER,
      payload: { appId: app.id, environmentId: development.id, name: SERVER_NAME },
    },
    srcId,
    store
  );
  ok("CREATE_SERVER", res);

  const orgRoles = R.indexBy(R.prop("name"), graphTypes(getState(srcId, store).graph).orgRoles);
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_CLI_USER,
      payload: {
        name: CLI_NAME,
        orgRoleId: orgRoles["Org Admin"].id,
        appUserGrants: [{ appId: app.id, appRoleId: (R.find(
          (r) => (r as Model.AppRole).name === "Admin",
          graphTypes(getState(srcId, store).graph).appRoles
        ) as Model.AppRole).id }],
      },
    },
    srcId,
    store
  );
  ok("CREATE_CLI_USER", res);

  // A second org user (invited) so the archive carries orgUsers.
  res = await dispatch(
    {
      type: Client.ActionType.INVITE_USERS,
      payload: [
        {
          user: {
            firstName: "Import",
            lastName: "User",
            email: USER_EMAIL,
            provider: "email",
            uid: USER_EMAIL,
            orgRoleId: orgRoles["Basic User"].id,
          },
        },
      ],
    },
    srcId,
    store
  );
  ok("INVITE_USERS", res);

  // ---------------- export ----------------
  const archivePath = path.join(OUT_DIR, "archive.json");
  res = await dispatch(
    { type: Client.ActionType.EXPORT_ORG, payload: { filePath: archivePath } },
    srcId,
    store
  );
  ok("EXPORT_ORG", res);
  const { encryptionKey } = (res.resultAction as any).payload as { encryptionKey: string };
  fs.writeFileSync(path.join(OUT_DIR, "key.txt"), encryptionKey + "\n");
  // Snapshot the DB with the source org + archive, before the target exists:
  // the Go replay restores this and imports the same archive.
  require("child_process").execSync(
    `docker exec envkey_community_mysql8 mysqldump --single-transaction envkey_development_community > "${path.join(OUT_DIR, "source_state.sql")}"`,
    { shell: "/bin/bash" }
  );
  fs.writeFileSync(path.join(OUT_DIR, "source_snapshot.json"), JSON.stringify(snapshot(getState(srcId, store)), null, 2));

  // ---------------- target org ----------------
  const tgtId = await register(store, TGT_EMAIL, TGT_ORG, "tgt-device");

  res = await dispatch(
    {
      type: Client.ActionType.DECRYPT_ORG_ARCHIVE,
      payload: { filePath: archivePath, encryptionKey },
    },
    tgtId,
    store
  );
  ok("DECRYPT_ORG_ARCHIVE", res);

  try {
    res = await dispatch(
      {
        type: Client.ActionType.IMPORT_ORG,
        payload: {
          importOrgUsers: true,
          importCliUsers: true,
          importServers: true,
          importLocalKeys: false,
          regenServerKeys: true,
        },
      },
      tgtId,
      store
    );
    ok("IMPORT_ORG", res);
  } catch (err) {
    console.error("IMPORT_ORG threw:", (err as Error).message);
    const failed = getState(tgtId, store);
    console.error("importOrgError:", JSON.stringify(failed.importOrgError));
    console.error("importOrgStatus:", JSON.stringify(failed.importOrgStatus));
  }
  console.log("import status:", JSON.stringify(res.state.importOrgStatus), "errors:", JSON.stringify({
    server: res.state.importOrgServerErrors,
    localKey: res.state.importOrgLocalKeyErrors,
  }));

  // Pull the imported envs back from the server to prove the values landed.
  const tgtGraph = graphTypes(getState(tgtId, store).graph);
  const byEnvParentId: Record<string, { envs: true; changesets: true }> = {};
  for (const parent of [...tgtGraph.apps, ...tgtGraph.blocks]) {
    byEnvParentId[parent.id] = { envs: true, changesets: true };
  }
  if (Object.keys(byEnvParentId).length > 0) {
    res = await dispatch(
      { type: Client.ActionType.FETCH_ENVS, payload: { byEnvParentId } },
      tgtId,
      store
    );
    ok("FETCH_ENVS(target)", res);
  }
  const tgtState = getState(tgtId, store);
  fs.writeFileSync(path.join(OUT_DIR, "target_snapshot.json"), JSON.stringify(snapshot(tgtState), null, 2));
  console.log("wrote", OUT_DIR);
  process.exit(0);
};

// Snapshot the parts of the merged state that matter for import parity. Ids
// are server-generated; the comparer maps them via importId/email/name.
const snapshot = (state: Client.State) => {
  const byType = graphTypes(state.graph);
  const roleName = (id: string) => {
    const role = state.graph[id] as any;
    if (!role) return "";
    return role.isDefault ? role.defaultName : role.name;
  };
  const envLabel = (env: any) => {
    if (!env) return "";
    const role = roleName(env.environmentRoleId);
    return env.isSub ? `${role}/${env.subName}` : role;
  };
  const envVariables = (env: any) => {
    const composite = `${env.id}||env`;
    const variables = (state.envs[composite]?.env ?? {}) as any;
    const out: Record<string, string> = {};
    for (const key of Object.keys(variables)) {
      const cell = variables[key];
      if (!cell) continue;
      if (cell.val !== undefined) out[key] = String(cell.val);
      else if (cell.inheritsEnvironmentId)
        out[key] = `inherits:${envLabel(state.graph[cell.inheritsEnvironmentId])}`;
    }
    return out;
  };
  const envsFor = (parentId: string) =>
    byType.environments
      .filter((e) => e.envParentId == parentId)
      .map((e) => ({ label: envLabel(e), variables: envVariables(e) }))
      .sort((a, b) => a.label.localeCompare(b.label));

  return {
    orgName: byType.org.name,
    apps: R.sortBy(R.prop("name") as any, byType.apps.map((app) => ({
      name: app.name,
      importId: (app as any).importId ?? null,
      blocks: byType.appBlocks
        .filter((ab) => ab.appId == app.id)
        .map((ab) => (state.graph[ab.blockId] as Model.Block).name)
        .sort(),
      envs: envsFor(app.id),
    }))),
    blocks: R.sortBy(R.prop("name") as any, byType.blocks.map((block) => ({
      name: block.name,
      importId: (block as any).importId ?? null,
      envs: envsFor(block.id),
    }))),
    servers: R.sortBy((s: any) => s.app + "|" + s.env + "|" + s.name, byType.servers.map((server) => ({
      app: (state.graph[server.appId] as Model.App).name,
      env: envLabel(state.graph[server.environmentId]),
      name: server.name,
    }))),
    cliUsers: R.sortBy(R.prop("name") as any, byType.cliUsers.map((cli) => ({
      name: cli.name,
      orgRole: roleName(cli.orgRoleId),
    }))),
    orgUsers: R.sortBy(R.prop("email") as any, byType.orgUsers.map((user) => ({
      email: user.email,
      firstName: user.firstName,
      lastName: user.lastName,
      orgRole: roleName(user.orgRoleId),
    }))),
    appUserGrants: R.sortBy((g: any) => g.app + "|" + g.user, byType.appUserGrants.map((grant) => ({
      app: (state.graph[grant.appId] as Model.App).name,
      user: (state.graph[grant.userId] as Model.OrgUser)?.email ?? "",
      appRole: roleName(grant.appRoleId),
    }))),
  };
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
