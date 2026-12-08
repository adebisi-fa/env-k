package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// PermittedObjects returns the graph objects visible to a user, mirroring
// getPermittedGraphObjects. The TS returns them grouped by type; getUserGraph
// immediately flattens those values and drops empties, so the flat list is all
// anything downstream needs.
//
// pubkeyRevocationRequests are omitted: the TS filters them with
// authz.canRevokeTrustedUserPubkey, which belongs to the authz layer (not yet
// ported). The permitted-graph fixture contains none, so parity holds until one
// appears — add them together with the authz port.
func (c *Ctx) PermittedObjects(userID, deviceID string) []*db.Object {
	return c.permittedObjects(userID, deviceID, false)
}

// PermittedObjectsIncludingDeleted keeps soft-deleted objects, for
// getUserGraph(..., includeDeleted=true) (FETCH_DELETED_GRAPH).
func (c *Ctx) PermittedObjectsIncludingDeleted(userID, deviceID string) []*db.Object {
	return c.permittedObjects(userID, deviceID, true)
}

func (c *Ctx) permittedObjects(userID, deviceID string, includeDeleted bool) []*db.Object {
	source := c.G
	if !includeDeleted {
		source = ActiveGraph(c.G)
	}
	byType := GraphTypes(source)

	user := c.G[userID]
	var orgRole *db.Object
	if user != nil {
		orgRole = c.G[bodyStr(user, "orgRoleId")]
	}
	if user == nil || orgRole == nil {
		return firstOf(byType["orgs"])
	}
	orgPerms := c.OrgPermissions(bodyStr(orgRole, "id"))
	autoAppRole := bodyStr(orgRole, "autoAppRoleId") != ""

	permittedApps := byType["apps"]
	if !autoAppRole {
		permittedApps = filter(permittedApps, func(app *db.Object) bool {
			return len(c.EnvParentPermissions(bodyStr(app, "id"), userID)) > 0
		})
	}
	appIDs := idSet(permittedApps)

	permittedAppBlocks := byType["appBlocks"]
	if !orgPerms["blocks_read_all"] {
		permittedAppBlocks = filter(permittedAppBlocks,
			func(b *db.Object) bool { return appIDs[bodyStr(b, "appId")] })
	}

	permittedBlocks := c.PermittedBlocksForUser(userID)
	blockIDs := idSet(permittedBlocks)

	permittedAppUserGrants := byType["appUserGrants"]
	if !autoAppRole {
		permittedAppUserGrants = filter(permittedAppUserGrants,
			func(g *db.Object) bool { return appIDs[bodyStr(g, "appId")] })
	}

	userIDs := unionOf(idSet(byType["orgUsers"]), idSet(byType["cliUsers"]))

	// app-level associations follow the permitted apps
	appScoped := [][]*db.Object{byType["servers"], byType["localKeys"],
		byType["includedAppRoles"], byType["generatedEnvkeys"]}
	if !autoAppRole {
		for i, objs := range appScoped {
			appScoped[i] = filter(objs, func(o *db.Object) bool {
				return appIDs[bodyStr(o, "appId")]
			})
		}
	}

	permittedEnvironments := filter(byType["environments"], func(env *db.Object) bool {
		parent := bodyStr(env, "envParentId")
		return appIDs[parent] || blockIDs[parent]
	})
	envIDs := idSet(permittedEnvironments)

	permittedVariableGroups := filter(byType["variableGroups"], func(vg *db.Object) bool {
		if sub := bodyStr(vg, "subEnvironmentId"); sub != "" {
			return envIDs[sub]
		}
		parent := bodyStr(vg, "envParentId")
		return appIDs[parent] || blockIDs[parent]
	})

	permittedGroupMembers := filter(byType["groupMemberships"], func(m *db.Object) bool {
		group := c.G[bodyStr(m, "groupId")]
		switch bodyStr(group, "objectType") {
		case "app":
			return appIDs[bodyStr(m, "objectId")]
		case "block":
			return blockIDs[bodyStr(m, "objectId")]
		case "orgUser":
			return userIDs[bodyStr(m, "objectId")]
		}
		return false
	})
	memberGroupIDs := map[string]bool{}
	for _, m := range permittedGroupMembers {
		memberGroupIDs[bodyStr(m, "groupId")] = true
	}

	permittedGroups := filter(byType["groups"], func(g *db.Object) bool {
		if orgPerms["org_manage_app_groups"] || orgPerms["org_manage_teams"] ||
			orgPerms["org_manage_block_groups"] {
			switch bodyStr(g, "objectType") {
			case "app":
				return orgPerms["org_manage_app_groups"]
			case "orgUser":
				return orgPerms["org_manage_teams"]
			case "block":
				return orgPerms["org_manage_block_groups"]
			}
			return false
		}
		return memberGroupIDs[bodyStr(g, "id")]
	})
	groupIDs := idSet(permittedGroups)

	// group associations: keep an object only if every referenced id is permitted
	type propSet struct {
		objs []*db.Object
		by   map[string]map[string]bool
	}
	groupScoped := []propSet{
		{byType["appUserGroups"], map[string]map[string]bool{"appId": appIDs, "userGroupId": groupIDs}},
		{byType["appGroupUserGroups"], map[string]map[string]bool{"appGroupId": groupIDs, "userGroupId": groupIDs}},
		{byType["appGroupUsers"], map[string]map[string]bool{"userId": userIDs, "appGroupId": groupIDs}},
		{byType["appGroupBlocks"], map[string]map[string]bool{"blockId": blockIDs, "appGroupId": groupIDs}},
		{byType["appBlockGroups"], map[string]map[string]bool{"appId": appIDs, "blockGroupId": groupIDs}},
		{byType["appGroupBlockGroups"], map[string]map[string]bool{"appGroupId": groupIDs, "blockGroupId": groupIDs}},
	}

	permitted := append([]*db.Object{}, byType["orgs"]...)
	permitted = append(permitted, permittedApps...)
	permitted = append(permitted, permittedBlocks...)
	permitted = append(permitted, byType["orgUsers"]...)
	permitted = append(permitted, byType["orgUserDevices"]...)
	permitted = append(permitted, byType["cliUsers"]...)
	permitted = append(permitted, byType["deviceGrants"]...)
	permitted = append(permitted, byType["invites"]...)
	permitted = append(permitted, byType["recoveryKeys"]...)
	permitted = append(permitted, permittedAppUserGrants...)
	permitted = append(permitted, permittedAppBlocks...)
	permitted = append(permitted, permittedGroupMembers...)
	permitted = append(permitted, permittedGroups...)
	for _, gs := range groupScoped {
		permitted = append(permitted, filter(gs.objs, func(o *db.Object) bool {
			for prop, allowed := range gs.by {
				if !allowed[bodyStr(o, prop)] {
					return false
				}
			}
			return true
		})...)
	}
	for _, objs := range appScoped {
		permitted = append(permitted, objs...)
	}
	permitted = append(permitted, permittedEnvironments...)
	permitted = append(permitted, permittedVariableGroups...)
	permitted = append(permitted, byType["orgRoles"]...)
	permitted = append(permitted, byType["appRoles"]...)
	permitted = append(permitted, byType["environmentRoles"]...)
	permitted = append(permitted, byType["appRoleEnvironmentRoles"]...)
	permitted = append(permitted, byType["externalAuthProviders"]...)
	permitted = append(permitted, byType["scimProvisioningProviders"]...)

	permitted = append(permitted, filter(byType["rootPubkeyReplacements"],
		func(r *db.Object) bool {
			processed, ok := r.Body["processedAtById"].(map[string]any)
			if !ok {
				return true
			}
			key := userID
			if deviceID != "" {
				key = deviceID
			}
			v, present := processed[key]
			return present && v == false
		})...)

	if orgPerms["org_manage_billing"] {
		permitted = append(permitted, byType["products"]...)
		permitted = append(permitted, byType["prices"]...)
		permitted = append(permitted, firstOf(byType["customers"])...)
		permitted = append(permitted, firstOf(byType["subscriptions"])...)
		permitted = append(permitted, firstOf(byType["paymentSources"])...)
	}
	if orgPerms["org_manage_integrations"] {
		permitted = append(permitted, firstOf(byType["vantaConnectedAccounts"])...)
	}
	// helpers like PermittedBlocksForUser walk the raw graph; the TS permitted
	// view is built from getActiveGraph, so drop anything soft-deleted here
	// (unless the includeDeleted variant asked for them).
	if includeDeleted {
		return permitted
	}
	return filter(permitted, func(o *db.Object) bool {
		return o.DeletedAt == nil || *o.DeletedAt == 0
	})
}

func filter(objs []*db.Object, keep func(*db.Object) bool) []*db.Object {
	out := make([]*db.Object, 0, len(objs))
	for _, o := range objs {
		if keep(o) {
			out = append(out, o)
		}
	}
	return out
}

func firstOf(objs []*db.Object) []*db.Object {
	if len(objs) == 0 {
		return nil
	}
	return objs[:1]
}

func idSet(objs []*db.Object) map[string]bool {
	s := make(map[string]bool, len(objs))
	for _, o := range objs {
		s[bodyStr(o, "id")] = true
	}
	return s
}
