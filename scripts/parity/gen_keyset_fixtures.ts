/**
 * Generates the key-distribution fixtures for the Go port of
 * getCurrentEncryptedKeys + keySetDifference (task 7.3b).
 *
 * Runs the REAL TS implementation (public/app/core/src/lib/graph/
 * current_encrypted_keys.ts, scoped.ts, blob keySetDifference) over a
 * synthetic but realistic org graph, and emits three fixture classes:
 *
 *   - current: the full key set for several access scopes (all, user, app,
 *     block) — the base for grant/rotation diffs.
 *   - grantDiff: keySetDifference(proposed, current) for a new appUserGrant,
 *     the shape every grant action (GRANT_APPS_ACCESS, CONNECT_BLOCKS,
 *     CREATE_GROUP_MEMBERSHIPS, UPDATE_USER_ROLES) POSTs.
 *   - emptyDiff: a revocation-shaped diff (delete a grant) must be empty.
 *
 * Output: public/app/client/cli/internal/coreproc/testdata/keyset_fixtures.json
 *
 * Run: scripts/parity/gen_keyset_fixtures.sh
 */
import * as fs from "fs";
import * as path from "path";

import { getCurrentEncryptedKeys } from "../../public/app/core/src/lib/graph/current_encrypted_keys";
import { keySetDifference } from "../../public/app/core/src/lib/blob";
import { DEFAULT_APP_ADMIN_PERMISSIONS } from "../../public/app/core/src/types/rbac/permissions";
import {
  getOrgAccessScopeForGroupMembers,
  getOrgAccessScopeForGroupMembership,
} from "../../public/app/core/src/lib/graph/groups";
import { getEnvironmentPermissions } from "../../public/app/core/src/lib/graph/permissions";

const NOW = 1000;

const pubkey = (id: string) => ({
  keys: {
    signingKey: Buffer.from(`sign-${id}`).toString("base64"),
    encryptionKey: Buffer.from(`enc-${id}`).toString("base64"),
  },
});

const orgSettings = {
  crypto: { requiresPassphrase: false, requiresLockout: false },
  auth: { inviteExpirationMs: 1, deviceGrantExpirationMs: 1, tokenExpirationMs: 1 },
  envs: { autoCommitLocals: false, autoCaps: true },
};

// One realistic org:
//   org-1 (owner role + basic role)
//   user-a (owner), user-b (basic), user-cli (cliUser), user-c (invited)
//   app-1 with Developer/Admin app roles, dev/prod/custom env roles,
//   env-dev, env-prod, sub feature of env-dev
//   block-1 connected to app-1 (appBlock), block envs dev/prod
//   appUserGroup -> user-b via group-1 (group membership)
//   local key + server + generated envkeys on app-1
const buildGraph = (): Record<string, any> => {
  const g: Record<string, any> = {
    "org-1": {
      type: "org", id: "org-1", name: "Org", creatorId: "user-a",
      graphUpdatedAt: 100, settings: orgSettings,
      serverEnvkeyCount: 0, deviceLikeCount: 0, createdAt: 10, updatedAt: 100,
    },
    "role-owner": {
      type: "orgRole", id: "role-owner", name: "Org Owner", isDefault: true,
      defaultName: "Org Owner", createdAt: 10,
    },
    "role-basic": {
      type: "orgRole", id: "role-basic", name: "Basic User", isDefault: true,
      defaultName: "Basic User", createdAt: 10,
    },
    "user-a": {
      type: "orgUser", id: "user-a", email: "a@test", firstName: "A", lastName: "One",
      orgRoleId: "role-owner", isCreator: true, inviteAcceptedAt: 10, createdAt: 10,
    },
    "user-b": {
      type: "orgUser", id: "user-b", email: "b@test", firstName: "B", lastName: "Two",
      orgRoleId: "role-basic", inviteAcceptedAt: 10, createdAt: 10,
    },
    "user-c": {
      type: "orgUser", id: "user-c", email: "c@test", firstName: "C", lastName: "Three",
      orgRoleId: "role-basic", createdAt: 10,
    },
    "user-cli": {
      type: "cliUser", id: "user-cli", name: "cli", orgRoleId: "role-basic",
      pubkey: pubkey("cli"), createdAt: 10,
    },
    "device-a": {
      type: "orgUserDevice", id: "device-a", name: "A laptop", userId: "user-a",
      pubkey: pubkey("device-a"), approvedByType: "creator", createdAt: 10,
    },
    "device-b1": {
      type: "orgUserDevice", id: "device-b1", name: "B laptop", userId: "user-b",
      pubkey: pubkey("device-b1"), approvedByType: "creator", createdAt: 10,
    },
    "device-b2": {
      type: "orgUserDevice", id: "device-b2", name: "B old", userId: "user-b",
      pubkey: pubkey("device-b2"), approvedByType: "creator",
      deactivatedAt: 50, createdAt: 10,
    },
    "invite-c": {
      type: "invite", id: "invite-c", inviteeId: "user-c", expiresAt: 5000,
      pubkey: pubkey("invite-c"), createdAt: 10,
    },
    "grant-c": {
      type: "deviceGrant", id: "grant-c", granteeId: "user-c", expiresAt: 5000,
      pubkey: pubkey("grant-c"), createdAt: 10,
    },
    "recovery-a": {
      type: "recoveryKey", id: "recovery-a", userId: "user-a",
      pubkey: pubkey("recovery-a"), createdAt: 10,
    },
    "app-1": {
      type: "app", id: "app-1", name: "App", envsOrLocalsUpdatedAt: 100,
      localsUpdatedAtByUserId: { "user-b": 100 }, createdAt: 10, updatedAt: 100,
    },
    "approle-dev": {
      type: "appRole", id: "approle-dev", name: "Developer", isDefault: true,
      defaultName: "Developer", createdAt: 10,
    },
    "approle-admin": {
      type: "appRole", id: "approle-admin", name: "Admin",
      hasFullEnvironmentPermissions: true,
      permissions: [...DEFAULT_APP_ADMIN_PERMISSIONS], createdAt: 10,
    },
    "envrole-dev": {
      type: "environmentRole", id: "envrole-dev", name: "Development", isDefault: true,
      defaultName: "Development", hasLocalKeys: true, hasServers: true, createdAt: 10,
    },
    "envrole-prod": {
      type: "environmentRole", id: "envrole-prod", name: "Production", isDefault: true,
      defaultName: "Production", createdAt: 10,
    },
    "envrole-custom": {
      type: "environmentRole", id: "envrole-custom", name: "Custom", createdAt: 10,
    },
    "approle-dev|envrole-custom": {
      type: "appRoleEnvironmentRole", id: "approle-dev|envrole-custom",
      appRoleId: "approle-dev", environmentRoleId: "envrole-custom",
      permissions: ["read", "read_meta", "read_branches", "read_branches_meta",
        "read_inherits", "read_branches_inherits", "read_history",
        "read_branches_history"], createdAt: 10,
    },
    "approle-admin|envrole-custom": {
      type: "appRoleEnvironmentRole", id: "approle-admin|envrole-custom",
      appRoleId: "approle-admin", environmentRoleId: "envrole-custom",
      permissions: ["read", "read_meta", "read_branches", "read_branches_meta",
        "read_inherits", "read_branches_inherits", "read_history",
        "read_branches_history"], createdAt: 10,
    },
    "env-dev": {
      type: "environment", id: "env-dev", envParentId: "app-1",
      environmentRoleId: "envrole-dev", envUpdatedAt: 100, createdAt: 10,
    },
    "env-prod": {
      type: "environment", id: "env-prod", envParentId: "app-1",
      environmentRoleId: "envrole-prod", envUpdatedAt: 100, createdAt: 10,
    },
    "env-custom": {
      type: "environment", id: "env-custom", envParentId: "app-1",
      environmentRoleId: "envrole-custom", envUpdatedAt: 100, createdAt: 10,
    },
    "env-dev-sub": {
      type: "environment", id: "env-dev-sub", envParentId: "app-1",
      environmentRoleId: "envrole-dev", isSub: true, parentEnvironmentId: "env-dev",
      subName: "Feature", envUpdatedAt: 100, createdAt: 10,
    },
    "app-1|user-a": {
      type: "appUserGrant", id: "app-1|user-a", appId: "app-1", userId: "user-a",
      appRoleId: "approle-admin", createdAt: 10,
    },
    "app-1|user-b": {
      type: "appUserGrant", id: "app-1|user-b", appId: "app-1", userId: "user-b",
      appRoleId: "approle-dev", createdAt: 10,
    },
    "group-1": {
      type: "group", id: "group-1", name: "Users", objectType: "orgUser", createdAt: 10,
    },
    "gm-1": {
      type: "groupMembership", id: "gm-1", groupId: "group-1", objectId: "user-b",
      createdAt: 10,
    },
    "aug-1": {
      type: "appUserGroup", id: "aug-1", appId: "app-1", userGroupId: "group-1",
      appRoleId: "approle-dev", createdAt: 10,
    },
    "block-1": {
      type: "block", id: "block-1", name: "Shared", envsOrLocalsUpdatedAt: 100,
      localsUpdatedAtByUserId: {}, createdAt: 10,
    },
    "benv-dev": {
      type: "environment", id: "benv-dev", envParentId: "block-1",
      environmentRoleId: "envrole-dev", envUpdatedAt: 100, createdAt: 10,
    },
    "benv-prod": {
      type: "environment", id: "benv-prod", envParentId: "block-1",
      environmentRoleId: "envrole-prod", envUpdatedAt: 100, createdAt: 10,
    },
    "ab-1": {
      type: "appBlock", id: "ab-1", appId: "app-1", blockId: "block-1",
      orderIndex: 0, createdAt: 10,
    },
    // Group-based connections: appBlockGroup (3), appGroupBlock (2), and
    // appGroupBlockGroup (1) must all resolve like appBlock does.
    "app-group-1": {
      type: "group", id: "app-group-1", name: "Apps", objectType: "app", createdAt: 10,
    },
    "block-group-1": {
      type: "group", id: "block-group-1", name: "Blocks", objectType: "block", createdAt: 10,
    },
    "gm-ag1": {
      type: "groupMembership", id: "gm-ag1", groupId: "app-group-1", objectId: "app-1",
      createdAt: 10,
    },
    "gm-bg1": {
      type: "groupMembership", id: "gm-bg1", groupId: "block-group-1", objectId: "block-2",
      orderIndex: 0, createdAt: 10,
    },
    "gm-bg4": {
      type: "groupMembership", id: "gm-bg4", groupId: "block-group-1", objectId: "block-4",
      orderIndex: 1, createdAt: 10,
    },
    "abg-1": {
      type: "appBlockGroup", id: "abg-1", appId: "app-1", blockGroupId: "block-group-1",
      orderIndex: 1, createdAt: 10,
    },
    "agb-1": {
      type: "appGroupBlock", id: "agb-1", appGroupId: "app-group-1", blockId: "block-3",
      orderIndex: 2, createdAt: 10,
    },
    "agbg-1": {
      type: "appGroupBlockGroup", id: "agbg-1", appGroupId: "app-group-1",
      blockGroupId: "block-group-1", orderIndex: 3, createdAt: 10,
    },
    "block-2": {
      type: "block", id: "block-2", name: "Block 2", envsOrLocalsUpdatedAt: 100,
      localsUpdatedAtByUserId: {}, createdAt: 10,
    },
    "b2env-dev": {
      type: "environment", id: "b2env-dev", envParentId: "block-2",
      environmentRoleId: "envrole-dev", envUpdatedAt: 100, createdAt: 10,
    },
    "block-3": {
      type: "block", id: "block-3", name: "Block 3", envsOrLocalsUpdatedAt: 100,
      localsUpdatedAtByUserId: {}, createdAt: 10,
    },
    "b3env-dev": {
      type: "environment", id: "b3env-dev", envParentId: "block-3",
      environmentRoleId: "envrole-dev", envUpdatedAt: 100, createdAt: 10,
    },
    "block-4": {
      type: "block", id: "block-4", name: "Block 4", envsOrLocalsUpdatedAt: 100,
      localsUpdatedAtByUserId: {}, createdAt: 10,
    },
    "b4env-dev": {
      type: "environment", id: "b4env-dev", envParentId: "block-4",
      environmentRoleId: "envrole-dev", envUpdatedAt: 100, createdAt: 10,
    },
    "local-key-1": {
      type: "localKey", id: "local-key-1", name: "locals", appId: "app-1",
      userId: "user-b", environmentId: "env-dev", pubkey: pubkey("local-key-1"),
      createdAt: 10,
    },
    "local-key-2": {
      type: "localKey", id: "local-key-2", name: "locals-a", appId: "app-1",
      userId: "user-a", environmentId: "env-dev", pubkey: pubkey("local-key-2"),
      createdAt: 10,
    },
    "server-1": {
      type: "server", id: "server-1", name: "server", appId: "app-1",
      environmentId: "env-dev", pubkey: pubkey("server-1"), createdAt: 10,
    },
    "gen-server-1": {
      type: "generatedEnvkey", id: "gen-server-1", keyableParentId: "server-1",
      appId: "app-1", environmentId: "env-dev", pubkey: pubkey("gen-server-1"),
      createdAt: 10,
    },
    "gen-local-1": {
      type: "generatedEnvkey", id: "gen-local-1", keyableParentId: "local-key-1",
      appId: "app-1", environmentId: "env-dev", pubkey: pubkey("gen-local-1"),
      createdAt: 10,
    },
  };
  return g;
};

const scope = (params: {
  userIds?: string[] | "all";
  envParentIds?: string[] | "all";
  deviceIds?: string[] | "all";
  environmentIds?: string[] | "all";
  keyableParentIds?: string[] | "all";
}) => {
  const res: Record<string, any> = {};
  if (params.userIds) {
    res.userIds = params.userIds == "all" ? "all" : new Set(params.userIds);
  }
  if (params.envParentIds) {
    res.envParentIds =
      params.envParentIds == "all" ? "all" : new Set(params.envParentIds);
  }
  if (params.deviceIds) {
    res.deviceIds = params.deviceIds == "all" ? "all" : new Set(params.deviceIds);
  }
  if (params.environmentIds) {
    res.environmentIds =
      params.environmentIds == "all" ? "all" : new Set(params.environmentIds);
  }
  if (params.keyableParentIds) {
    res.keyableParentIds =
      params.keyableParentIds == "all" ? "all" : new Set(params.keyableParentIds);
  }
  return res;
};

const graph = buildGraph();
const proposedGrant = buildGraph();
proposedGrant["app-1|user-c"] = {
  type: "appUserGrant", id: "app-1|user-c", appId: "app-1", userId: "user-c",
  appRoleId: "approle-admin", createdAt: 100,
};
const revokedGraph = buildGraph();
delete revokedGraph["app-1|user-b"];

const scopes: Record<string, any> = {
  all: "all",
  userBApp: scope({ userIds: ["user-b"], envParentIds: ["app-1"], environmentIds: "all", keyableParentIds: "all" }),
  userABlocks: scope({ userIds: ["user-a"], envParentIds: ["app-1", "block-1"], environmentIds: "all", keyableParentIds: "all" }),
  userCAll: scope({ userIds: ["user-c"], envParentIds: "all", keyableParentIds: "all" }),
  userBDevice: scope({ userIds: ["user-b"], deviceIds: ["device-b1"] }),
};

const current: Record<string, any> = {};
for (const [name, s] of Object.entries(scopes)) {
  current[name] = getCurrentEncryptedKeys(graph, s as any, NOW, true);
}

const grantDiff = keySetDifference(
  getCurrentEncryptedKeys(proposedGrant, "all" as any, NOW, true),
  getCurrentEncryptedKeys(graph, "all" as any, NOW, true)
);

const revocationDiff = keySetDifference(
  getCurrentEncryptedKeys(revokedGraph, "all" as any, NOW, true),
  getCurrentEncryptedKeys(graph, "all" as any, NOW, true)
);

const serializeScope = (s: any) =>
  s == "all"
    ? "all"
    : Object.fromEntries(
        Object.entries(s as Record<string, any>).map(([k, v]) => [
          k,
          v instanceof Set ? Array.from(v) : v,
        ])
      );

const groupScopes = {
  membershipOrgUser: getOrgAccessScopeForGroupMembership(graph, "group-1", "user-b"),
  membershipApp: getOrgAccessScopeForGroupMembership(graph, "app-group-1", "app-1"),
  membershipBlock: getOrgAccessScopeForGroupMembership(graph, "block-group-1", "block-2"),
  membersOrgUser: getOrgAccessScopeForGroupMembers(graph, "group-1"),
  membersApp: getOrgAccessScopeForGroupMembers(graph, "app-group-1"),
  membersAppBlocks: getOrgAccessScopeForGroupMembers(graph, "app-group-1", true),
  membersBlock: getOrgAccessScopeForGroupMembers(graph, "block-group-1"),
};

const accessCases: Record<string, any> = {
  grantDev: {
    orgRoleId: "role-basic",
    appUserGrants: [{ appId: "app-1", appRoleId: "approle-dev" }],
  },
  viaUserGroup: { orgRoleId: "role-basic", userGroupIds: ["group-1"] },
  ownerOnly: { orgRoleId: "role-owner" },
  grantAdmin: {
    orgRoleId: "role-basic",
    appUserGrants: [{ appId: "app-1", appRoleId: "approle-admin" }],
  },
};
const accessPermissionEnvs = ["env-dev", "env-prod", "env-custom", "env-dev-sub", "benv-dev", "b2env-dev"];
const accessPermissions: Record<string, any> = {};
for (const [caseName, accessParams] of Object.entries(accessCases)) {
  accessPermissions[caseName] = {};
  for (const envId of accessPermissionEnvs) {
    const perms = getEnvironmentPermissions(graph, envId, undefined, accessParams as any);
    accessPermissions[caseName][envId] = Array.from(perms).sort();
  }
}

const fixture = {
  now: NOW,
  accessPermissions,
  groupScopes: Object.fromEntries(
    Object.entries(groupScopes).map(([name, scope]) => [name, serializeScope(scope)])
  ),
  graph,
  scopes: Object.fromEntries(
    Object.entries(scopes).map(([name, s]) => [
      name,
      s == "all"
        ? "all"
        : Object.fromEntries(
            Object.entries(s as Record<string, any>).map(([k, v]) => [
              k,
              v instanceof Set ? Array.from(v) : v,
            ])
          ),
    ])
  ),
  current,
  grantDiff,
  revocationDiff,
};

const OUT = path.join(
  __dirname,
  "../../public/app/client/cli/internal/coreproc/testdata/keyset_fixtures.json"
);
fs.mkdirSync(path.dirname(OUT), { recursive: true });
fs.writeFileSync(OUT, JSON.stringify(fixture, null, 2) + "\n");
console.log(
  "wrote",
  OUT,
  "scope keys:",
  Object.keys(current).length,
  "grantDiff leaves:",
  JSON.stringify(grantDiff).length
);
