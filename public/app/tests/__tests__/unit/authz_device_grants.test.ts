import { authz } from "@core/lib/graph";
import { Graph } from "@core/types";

/**
 * authz.canCreateDeviceGrant for a grantor whose org role grants
 * org_approve_devices_for_permitted but not org_manage_user_devices (a Basic
 * User, in the default roles). That branch is supposed to check, for each app the
 * *grantee* has a role on, that the grantor can approve devices on that app and
 * may invite the grantee's app role there.
 */
const orgId = "org-1";
const grantorId = "user-grantor";
const granteeId = "user-grantee";
const orgRoleId = "orgrole-device-approver";
const appId = "app-1";
const grantorAppRoleId = "approle-approver";
const granteeAppRoleId = "approle-grantee";
const uninvitableAppRoleId = "approle-uninvitable";

const graphWithGranteeAppRole = (roleForGrantee: string): Graph.Graph =>
  ({
    [orgId]: {
      type: "org",
      id: orgId,
      name: "Org",
      settings: {},
      graphUpdatedAt: 0,
    },
    [orgRoleId]: {
      type: "orgRole",
      id: orgRoleId,
      name: "Device Approver",
      isDefault: false,
      permissions: ["org_approve_devices_for_permitted"],
      canInviteOrgRoleIds: [orgRoleId],
      canManageOrgRoleIds: [],
    },
    [grantorId]: {
      type: "orgUser",
      id: grantorId,
      orgRoleId,
      email: "grantor@example.com",
      firstName: "Grant",
      lastName: "Or",
      isCreator: true,
    },
    [granteeId]: {
      type: "orgUser",
      id: granteeId,
      orgRoleId,
      email: "grantee@example.com",
      firstName: "Grant",
      lastName: "Ee",
      isCreator: true,
    },
    [appId]: {
      type: "app",
      id: appId,
      name: "App",
      localsUpdatedAtByUserId: {},
      localsEncryptedBy: {},
    },
    // the grantor's app role can approve devices and invite the grantee's role
    [grantorAppRoleId]: {
      type: "appRole",
      id: grantorAppRoleId,
      name: "Approver",
      isDefault: false,
      permissions: ["app_approve_user_devices"],
      canInviteAppRoleIds: [granteeAppRoleId],
      canManageAppRoleIds: [],
    },
    [granteeAppRoleId]: {
      type: "appRole",
      id: granteeAppRoleId,
      name: "Grantee",
      isDefault: false,
      permissions: [],
      canInviteAppRoleIds: [],
      canManageAppRoleIds: [],
    },
    [uninvitableAppRoleId]: {
      type: "appRole",
      id: uninvitableAppRoleId,
      name: "Uninvitable",
      isDefault: false,
      permissions: [],
      canInviteAppRoleIds: [],
      canManageAppRoleIds: [],
    },
    [`grant-${grantorId}`]: {
      type: "appUserGrant",
      id: `grant-${grantorId}`,
      appId,
      userId: grantorId,
      appRoleId: grantorAppRoleId,
    },
    [`grant-${granteeId}`]: {
      type: "appUserGrant",
      id: `grant-${granteeId}`,
      appId,
      userId: granteeId,
      appRoleId: roleForGrantee,
    },
  } as unknown) as Graph.Graph;

const withoutGrant = (graph: Graph.Graph, id: string) => {
  const { [id]: _removed, ...rest } = graph;
  return rest as Graph.Graph;
};

describe("authz.canCreateDeviceGrant", () => {
  test("allows a grant when the grantor may approve devices on the grantee's app role", () => {
    expect(
      authz.canCreateDeviceGrant(
        graphWithGranteeAppRole(granteeAppRoleId),
        grantorId,
        granteeId
      )
    ).toBe(true);
  });

  test("denies a grant when the grantee's app role is not one the grantor may invite", () => {
    expect(
      authz.canCreateDeviceGrant(
        graphWithGranteeAppRole(uninvitableAppRoleId),
        grantorId,
        granteeId
      )
    ).toBe(false);
  });

  test("denies a grant when the grantor has no app role on the grantee's app", () => {
    expect(
      authz.canCreateDeviceGrant(
        withoutGrant(graphWithGranteeAppRole(granteeAppRoleId), `grant-${grantorId}`),
        grantorId,
        granteeId
      )
    ).toBe(false);
  });
});
