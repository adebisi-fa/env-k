package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/rbac"
)

// AppUserGrantsByComposite indexes appUserGrants by "userId|appId" (mirrors
// indexed_graph.getAppUserGrantsByComposite). Deleted grants are kept; callers
// check deletion at use, matching the TS.
func AppUserGrantsByComposite(g map[string]*db.Object) map[string]*db.Object {
	m := map[string]*db.Object{}
	for _, o := range g {
		if bodyStr(o, "type") == "appUserGrant" {
			m[bodyStr(o, "userId")+"|"+bodyStr(o, "appId")] = o
		}
	}
	return m
}

// AppRolesFromGraph builds the map getAppPermissions needs.
func AppRolesFromGraph(g map[string]*db.Object) map[string]rbac.AppRole {
	out := map[string]rbac.AppRole{}
	for _, o := range g {
		if bodyStr(o, "type") != "appRole" {
			continue
		}
		role := rbac.AppRole{
			Type:              "appRole",
			IsDefault:         bodyBool(o, "isDefault"),
			DefaultName:       bodyStr(o, "defaultName"),
			Permissions:       bodyStrSlice(o, "permissions"),
			AddPermissions:    bodyStrSlice(o, "addPermissions"),
			RemovePermissions: bodyStrSlice(o, "removePermissions"),
		}
		if e := bodyStr(o, "extendsRoleId"); e != "" {
			role.ExtendsRoleId = &e
		}
		out[bodyStr(o, "id")] = role
	}
	return out
}

// GetAppRoleForUserOrInvitee resolves the app role a user holds for an app:
// the org role's autoAppRoleId (org admin/owner see every app), else a direct
// appUserGrant. The team/group path (getAppUserGroupAssoc) is a later layer — it
// needs groupMemberships/appUserGroups/appGroupUsers and a teams fixture to
// validate against; the current permitted-graph fixture has no groups.
func GetAppRoleForUserOrInvitee(g map[string]*db.Object, grants map[string]*db.Object, appId, userID string) *db.Object {
	user := g[userID]
	if user == nil {
		return nil
	}
	orgRole := g[bodyStr(user, "orgRoleId")]
	var appRoleId string
	if auto := bodyStr(orgRole, "autoAppRoleId"); auto != "" {
		appRoleId = auto
	} else if grant := grants[userID+"|"+appId]; grant != nil && !isDeleted(grant) {
		appRoleId = bodyStr(grant, "appRoleId")
	}
	if appRoleId == "" {
		return nil
	}
	return g[appRoleId]
}

// GetEnvParentPermissions returns the app permissions a user has on an app
// (envParent.type == "app"). The block branch (connected-app permission
// intersection) is a later layer.
func GetEnvParentPermissions(g map[string]*db.Object, grants map[string]*db.Object, envParentID, userID string) map[string]bool {
	ep := g[envParentID]
	if ep == nil || bodyStr(ep, "type") != "app" {
		return map[string]bool{}
	}
	appRole := GetAppRoleForUserOrInvitee(g, grants, envParentID, userID)
	if appRole == nil {
		return map[string]bool{}
	}
	return rbac.GetAppPermissions(AppRolesFromGraph(g), bodyStr(appRole, "id"))
}

// --- local body readers (graph objects are decoded db rows) ---

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func bodyBool(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}

func bodyStrSlice(o *db.Object, k string) []string {
	if o == nil {
		return nil
	}
	raw, ok := o.Body[k].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func isDeleted(o *db.Object) bool { return o != nil && o.DeletedAt != nil && *o.DeletedAt > 0 }
