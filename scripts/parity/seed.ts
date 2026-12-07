// envk parity harness — deterministic API state seeder.
//
// Mirrors public/app/tests/__tests__/helpers/auth_helper.ts registerWithEmail
// flow without jest: registers the owner org/device via the in-process core
// client engine (test_core), seeds apps/envs/blocks/teams/invites with FIXED
// names, and writes seed.json (invite tokens for the CLI sandbox device).
//
// Run via scripts/parity/setup.sh (ts-node from public/app/tests).
// All data here is synthetic local-API data. No live account data.

import "./seed_dotenv"; // must stay first: loads express .env files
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
import { getEnvWithMeta } from "@core/lib/client/envs";
import { getActiveVerificationsWithEmail } from "@api_shared/models/email_verifications";
import { query } from "@api_shared/db";
import { graphTypes, getEnvironmentsByEnvParentId } from "@core/lib/graph";
import { Api, Client, Model, Rbac } from "@core/types";

const hostUrl = process.env.DOMAIN;
if (!hostUrl) {
  throw new Error("Missing DOMAIN from express .env");
}
setApiHost(hostUrl);

const communityAuth = process.env.COMMUNITY_AUTH_DEV_ONLY;
if (!communityAuth) {
  throw new Error("Missing COMMUNITY_AUTH_DEV_ONLY from express .community.env");
}

// Fixed identities — deterministic across seeds (no random testId like jest helpers).
const OWNER_EMAIL = "parity-owner@parity.local";
const ADMIN_EMAIL = "parity-admin@parity.local";
const BASIC_EMAIL = "parity-basic@parity.local";
const ORG_NAME = "Parity Org";
const APP_NAME = "parity-app";
const BLOCK_NAME = "parity-block";
const TEAM_NAME = "parity-team";

const ok = (label: string, res: Client.DispatchResult) => {
  if (!res.success) {
    console.error(`${label} FAILED`, JSON.stringify(res.resultAction));
    process.exit(1);
  }
  console.log(`${label} ok`);
};

const main = async () => {
  // one device-store context for all owner dispatches (mirrors registerWithEmail,
  // which registers + approves in the getTestId() store)
  const store = getTestId();
  // --- register owner org + device (mirrors registerWithEmail) ---
  let res = await dispatch(
    {
      type: Api.ActionType.CREATE_EMAIL_VERIFICATION,
      payload: {
        authType: "sign_up",
        email: OWNER_EMAIL,
        communityAuth,
      },
    },
    undefined
  );
  ok("CREATE_EMAIL_VERIFICATION", res);

  const emailVerification = (
    await getActiveVerificationsWithEmail(OWNER_EMAIL, undefined)
  )[0];
  if (!emailVerification) {
    throw new Error("no email verification row found");
  }

  res = await dispatch(
    {
      type: Client.ActionType.REGISTER,
      payload: {
        test: true,
        user: {
          firstName: "Parity",
          lastName: "Owner",
          email: OWNER_EMAIL,
        },
        org: { name: ORG_NAME, settings: getDefaultOrgSettings() },
        device: { name: "seed-device" },
        provider: "email",
        emailVerificationToken: emailVerification.token,
        hostType: "community",
        communityAuth,
      },
    },
    undefined
  );
  ok("REGISTER", res);
  const { userId: ownerId } = (res.resultAction as any).payload as {
    userId: string;
  };

  // approve owner's own device (same store context as registration)
  res = await dispatch(
    {
      type: Client.ActionType.APPROVE_DEVICES,
      payload: [{ granteeId: ownerId }],
    },
    ownerId,
    store
  );
  ok("APPROVE_DEVICES", res);

  // --- app ---
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_APP,
      payload: { name: APP_NAME, settings: { autoCaps: true } },
    },
    ownerId,
    store
  );
  ok("CREATE_APP", res);
  const app = R.last(
    R.sortBy(
      R.prop("createdAt"),
      graphTypes(res.state.graph).apps.filter(R.propEq("name", APP_NAME))
    )
  ) as Model.App;

  const environmentsByRoleName = R.indexBy(
    ({ environmentRoleId }) =>
      (res.state.graph[environmentRoleId] as Rbac.EnvironmentRole).name,
    (getEnvironmentsByEnvParentId(res.state.graph)[app.id] ?? []).filter(
      R.complement(R.prop("isSub"))
    )
  );
  const [development, staging, production] = R.props<string, Model.Environment>(
    ["Development", "Staging", "Production"],
    environmentsByRoleName
  );

  // --- envs: import + commit fixed values (gives versions history) ---
  res = await dispatch(
    {
      type: Client.ActionType.IMPORT_ENVIRONMENT,
      payload: {
        envParentId: app.id,
        environmentId: development.id,
        parsed: {
          PARITY_KEY1: "parity-value-1",
          PARITY_KEY2: "parity-value-2",
        },
      },
    },
    ownerId,
    store
  );
  ok("IMPORT_ENVIRONMENT", res);
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_ENTRY_ROW,
      payload: {
        envParentId: app.id,
        entryKey: "PARITY_KEY3",
        vals: {
          [development.id]: { val: "parity-value-3" },
          [staging.id]: { val: "parity-value-3-staging" },
          [production.id]: { val: "parity-value-3-prod" },
        },
      },
    },
    ownerId,
    store
  );
  ok("CREATE_ENTRY_ROW", res);
  res = await dispatch(
    {
      type: Client.ActionType.COMMIT_ENVS,
      payload: {
        message: "parity seed commit",
        pendingEnvironmentIds: [development.id, staging.id, production.id],
      },
    },
    ownerId,
    store
  );
  ok("COMMIT_ENVS", res);

  // verify the committed state actually contains the seeded values (no race:
  // setup.sh only snapshots after this check passes)
  const committed = getEnvWithMeta(getState(ownerId, store), {
    envParentId: app.id,
    environmentId: development.id,
  }).variables as Record<string, { val: string } | undefined>;
  const expected: Record<string, string> = {
    PARITY_KEY1: "parity-value-1",
    PARITY_KEY2: "parity-value-2",
    PARITY_KEY3: "parity-value-3",
  };
  for (const [k, v] of Object.entries(expected)) {
    if (committed[k]?.val !== v) {
      console.error(
        `SEED VERIFY FAILED: ${k} expected ${JSON.stringify(
          v
        )} got ${JSON.stringify(committed[k])}`
      );
      process.exit(1);
    }
  }
  console.log("SEED VERIFY ok: committed envs contain PARITY_KEY1/2/3");

  // --- block ---
  res = await dispatch(
    {
      type: Client.ActionType.CREATE_BLOCK,
      payload: { name: BLOCK_NAME, settings: { autoCaps: true } },
    },
    ownerId,
    store
  );
  ok("CREATE_BLOCK", res);
  const block = R.last(
    R.sortBy(
      R.prop("createdAt"),
      graphTypes(res.state.graph).blocks.filter(R.propEq("name", BLOCK_NAME))
    )
  ) as Model.Block;

  // connect the block to the app so `blocks list <app>` has a row
  res = await dispatch(
    {
      type: Client.ActionType.CONNECT_BLOCKS,
      payload: [{ blockId: block.id, appId: app.id, orderIndex: 0 }],
    },
    ownerId,
    store
  );
  ok("CONNECT_BLOCKS", res);

  // --- team: NOT supported by the community API (cloud-only) — the teams
  // group fixtures capture the deterministic error path instead ---

  // --- invite the CLI sandbox user (Org Owner: full perms incl. org settings
  // and archive export) + a basic user so users list has >1 row ---
  const orgRoles = R.indexBy(
    R.prop("name"),
    graphTypes(getState(ownerId, store).graph).orgRoles
  );
  res = await dispatch<Client.Action.ClientActions["InviteUsers"]>(
    {
      type: Client.ActionType.INVITE_USERS,
      payload: [
        {
          user: {
            firstName: "Parity",
            lastName: "Admin",
            email: ADMIN_EMAIL,
            provider: "email",
            uid: ADMIN_EMAIL,
            orgRoleId: orgRoles["Org Owner"].id,
          },
        },
        {
          user: {
            firstName: "Parity",
            lastName: "Basic",
            email: BASIC_EMAIL,
            provider: "email",
            uid: BASIC_EMAIL,
            orgRoleId: orgRoles["Basic User"].id,
          },
        },
      ],
    },
    ownerId,
    store
  );
  ok("INVITE_USERS", res);

  const state = getState(ownerId, store);
  const adminInvite = state.generatedInvites.find(
    (i) => i.user.email === ADMIN_EMAIL
  ) as Client.State["generatedInvites"][0];
  if (!adminInvite) {
    console.error("admin invite not found in generatedInvites");
    process.exit(1);
  }
  // invite emailToken is the invite pointer skey written by the API
  // (same lookup as tests/__tests__/helpers/invites_helper.ts acceptInvite)
  const [{ skey: inviteToken }] = await query<Api.Db.InvitePointer>({
    pkey: ["invite", adminInvite.identityHash].join("|"),
    transactionConn: undefined,
  });
  const encryptionToken = [
    adminInvite.identityHash,
    adminInvite.encryptionKey,
  ].join("_");
  if (!inviteToken) {
    console.error("invite pointer row not found");
    process.exit(1);
  }

  const seed = {
    hostUrl,
    orgName: ORG_NAME,
    ownerEmail: OWNER_EMAIL,
    adminEmail: ADMIN_EMAIL,
    basicEmail: BASIC_EMAIL,
    appName: APP_NAME,
    blockName: BLOCK_NAME,
    teamName: TEAM_NAME,
    inviteToken,
    encryptionToken,
  };
  const outPath = path.resolve(__dirname, ".state/seed.json");
  fs.mkdirSync(path.dirname(outPath), { recursive: true });
  fs.writeFileSync(outPath, JSON.stringify(seed, null, 2) + "\n");
  console.log("wrote", outPath);
  process.exit(0);
};

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
