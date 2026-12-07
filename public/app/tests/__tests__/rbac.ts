import "./helpers/dotenv_helper";
import { getTestId, getState, dispatch } from "./helpers/test_helper";
import { registerWithEmail } from "./helpers/auth_helper";
import { createApp } from "./helpers/apps_helper";
import { acceptInvite } from "./helpers/invites_helper";
import { Client, Api, Rbac } from "@core/types";
import { graphTypes } from "@core/lib/graph";
import * as R from "ramda";

const permissions: Rbac.EnvironmentPermission[] = [
  "read",
  "read_meta",
  "read_inherits",
  "read_history",
];

describe("environment role RBAC", () => {
  test("create, update, settings, reorder, delete", async () => {
    const { userId: ownerId } = await registerWithEmail(
      `success+rbac-${getTestId()}@simulator.amazonses.com`
    );
    let state = getState(ownerId);
    const { id: appId } = await createApp(ownerId, "RBAC App");

    const { appRoles } = graphTypes(state.graph);
    const appRoleEnvironments = Object.fromEntries(
      appRoles
        .filter((role) => !role.hasFullEnvironmentPermissions)
        .map((role) => [role.id, permissions])
    );

    // create a custom role for every app, with environments auto-created
    const createRes = await dispatch(
      {
        type: Client.ActionType.RBAC_CREATE_ENVIRONMENT_ROLE,
        payload: {
          name: "Custom Role",
          description: "RBAC test role",
          hasLocalKeys: true,
          hasServers: true,
          defaultAllApps: true,
          defaultAllBlocks: false,
          settings: { autoCommit: false },
          appRoleEnvironmentRoles: appRoleEnvironments,
        },
      },
      ownerId
    );
    expect(createRes.success).toBeTrue();

    state = getState(ownerId);
    const byType = graphTypes(state.graph);
    const role = R.find(R.propEq("name", "Custom Role"), byType.environmentRoles)!;
    expect(role).toBeObject();
    expect(role.isDefault).toBeFalse();

    const roleEnvironments = byType.environments.filter(
      (env) => env.environmentRoleId == role.id
    );
    expect(roleEnvironments.map((env) => env.envParentId)).toEqual([appId]);
    expect(
      byType.appRoleEnvironmentRoles.filter(
        (arer) => arer.environmentRoleId == role.id
      ).length
    ).toBe(Object.keys(appRoleEnvironments).length);

    // rename + settings update
    let res = await dispatch(
      {
        type: Client.ActionType.RBAC_UPDATE_ENVIRONMENT_ROLE,
        payload: {
          id: role.id,
          name: "Custom Role Renamed",
          settings: { autoCommit: false },
        },
      },
      ownerId
    );
    expect(res.success).toBeTrue();
    state = getState(ownerId);
    let updated = state.graph[role.id] as Rbac.EnvironmentRole;
    expect(updated.name).toBe("Custom Role Renamed");
    expect(updated.settings).toEqual({ autoCommit: false });

    res = await dispatch(
      {
        type: Api.ActionType.RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS,
        payload: { id: role.id, settings: { autoCommit: true } },
      },
      ownerId
    );
    expect(res.success).toBeTrue();
    state = getState(ownerId);
    updated = state.graph[role.id] as Rbac.EnvironmentRole;
    expect(updated.settings).toEqual({ autoCommit: true });

    // reorder every role (the payload is the full id -> order map)
    const roles = graphTypes(state.graph).environmentRoles;
    const order = Object.fromEntries(
      roles
        .slice()
        .sort((a, b) => a.orderIndex - b.orderIndex)
        .map((r, i) => [r.id, roles.length - 1 - i])
    );
    res = await dispatch(
      {
        type: Api.ActionType.RBAC_REORDER_ENVIRONMENT_ROLES,
        payload: order,
      },
      ownerId
    );
    expect(res.success).toBeTrue();
    state = getState(ownerId);
    for (const [id, index] of Object.entries(order)) {
      expect((state.graph[id] as Rbac.EnvironmentRole).orderIndex).toBe(index);
    }

    // delete removes the role, its environments and role joins
    res = await dispatch(
      {
        type: Api.ActionType.RBAC_DELETE_ENVIRONMENT_ROLE,
        payload: { id: role.id },
      },
      ownerId
    );
    expect(res.success).toBeTrue();
    state = getState(ownerId);
    expect(state.graph[role.id]).toBeUndefined();
    expect(
      graphTypes(state.graph).environments.filter(
        (env) => env.environmentRoleId == role.id
      )
    ).toEqual([]);
  });

  test("basic users cannot manage environment roles", async () => {
    const { userId: ownerId } = await registerWithEmail(
      `success+rbac-${getTestId()}@simulator.amazonses.com`
    );
    let state = getState(ownerId);
    const { orgRoles, appRoles } = graphTypes(state.graph);
    const basicRole = R.indexBy(R.prop("name"), orgRoles)["Basic User"];

    await dispatch(
      {
        type: Client.ActionType.INVITE_USERS,
        payload: [
          {
            user: {
              firstName: "Basic",
              lastName: "User",
              email: `success+rbac-basic-${getTestId()}@simulator.amazonses.com`,
              provider: <const>"email",
              uid: `success+rbac-basic-${getTestId()}@simulator.amazonses.com`,
              orgRoleId: basicRole.id,
            },
          },
        ],
      },
      ownerId
    );
    state = getState(ownerId);
    await acceptInvite(state.generatedInvites.slice(-1)[0]);
    const inviteeId = state.generatedInvites.slice(-1)[0].user.id;

    const appRoleEnvironments = Object.fromEntries(
      appRoles
        .filter((role) => !role.hasFullEnvironmentPermissions)
        .map((role) => [role.id, permissions])
    );
    const res = await dispatch(
      {
        type: Client.ActionType.RBAC_CREATE_ENVIRONMENT_ROLE,
        payload: {
          name: "Forbidden Role",
          description: "should be refused",
          hasLocalKeys: false,
          hasServers: false,
          defaultAllApps: false,
          defaultAllBlocks: false,
          settings: { autoCommit: false },
          appRoleEnvironmentRoles: appRoleEnvironments,
        },
      },
      inviteeId
    );
    expect(res.success).toBeFalse();
    expect(
      (res.resultAction as any).payload.errorStatus ??
        (res.resultAction as any).payload.error?.code
    ).toBe(403);
  });
});
