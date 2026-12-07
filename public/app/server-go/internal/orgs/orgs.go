// Package orgs ports the org-level graph actions.
package orgs

import (
	"encoding/json"
	"net"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// RenameOrg handles RENAME_ORG (org_rename).
var RenameOrg = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_rename") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		org := graph.Replace(g, c.OrgID())
		org.Body["name"] = p.Name
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}

// UpdateOrgSettings handles UPDATE_ORG_SETTINGS (org_manage_settings).
var UpdateOrgSettings = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_settings") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var settings map[string]any
		if err := json.Unmarshal(payload, &settings); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		org := graph.Replace(g, c.OrgID())
		org.Body["settings"] = settings
		if isImport, _ := settings["isImport"].(bool); isImport {
			org.Body["orgSettingsImported"] = true
		}
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}

// SetOrgAllowedIPs handles SET_ORG_ALLOWED_IPS (org_manage_firewall): validates
// the IP lists, refuses to lock the caller out, and re-derives every generated
// envkey's allowed IPs.
var SetOrgAllowedIPs = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_firewall") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			EnvironmentRoleIpsAllowed map[string]any `json:"environmentRoleIpsAllowed"`
			LocalIpsAllowed           []string       `json:"localIpsAllowed"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if p.EnvironmentRoleIpsAllowed == nil {
			return res, api.Err("missing environmentRoleIpsAllowed", 422)
		}
		if p.LocalIpsAllowed != nil {
			for _, ip := range p.LocalIpsAllowed {
				if !isValidIPOrCIDR(ip) {
					return res, api.Err("Invalid IP or CIDR address", 422)
				}
			}
			if !auth.IPMatchesAny(c.RequestIP, p.LocalIpsAllowed) {
				return res, api.Err("Current user IP not allowed by localIpsAllowed", 422)
			}
		}
		for _, ipsAny := range p.EnvironmentRoleIpsAllowed {
			ips, _ := ipsAny.([]any)
			for _, ipAny := range ips {
				if s, ok := ipAny.(string); ok && !isValidIPOrCIDR(s) {
					return res, api.Err("Invalid IP or CIDR address", 422)
				}
			}
		}

		org := graph.Replace(g, c.OrgID())
		org.Body["localIpsAllowed"] = p.LocalIpsAllowed
		org.Body["environmentRoleIpsAllowed"] = p.EnvironmentRoleIpsAllowed
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org

		ctx := graph.NewCtx(g)
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			env := g[bodyStr(ge, "environmentId")]
			if env == nil {
				continue
			}
			next := graph.Replace(g, bodyStr(ge, "id"))
			if allowed := ctx.AppAllowedIPs(bodyStr(ge, "appId"), bodyStr(env, "environmentRoleId")); allowed != nil {
				next.Body["allowedIps"] = allowed
			} else {
				delete(next.Body, "allowedIps")
			}
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(ge, "id")] = next
		}
		return res, nil
	},
}

func isValidIPOrCIDR(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

// RenameUser handles RENAME_USER (canManageOrgUser on the target).
var RenameUser = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanManageOrgUser(c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id        string `json:"id"`
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		user := graph.Replace(g, p.Id)
		user.Body["firstName"] = p.FirstName
		user.Body["lastName"] = p.LastName
		user.Body["updatedAt"] = now
		user.UpdatedAt = now
		g[p.Id] = user
		return res, nil
	},
}

// DeleteOrg handles DELETE_ORG: erases every org row and its key material.
var DeleteOrg = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !c.Auth.OrgPermissions["org_delete"] {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		orgID := c.OrgID()
		for _, o := range g {
			if o.Pkey == "billing" {
				continue
			}
			res.Items.SoftDeleteKeys = append(res.Items.SoftDeleteKeys,
				db.DbKey{Pkey: o.Pkey, Skey: o.Skey})
		}
		// the whole org's key material goes with it (the TS set-diff reduces to
		// this for a full delete). Generated-envkey rows are keyed by
		// envkeyIdPart and are not org-scoped on the pkey, so delete exactly the
		// ones in this org's graph — never the global "envkey|" prefix.
		res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
			db.Scope{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true},
			db.Scope{Pkey: "encryptedBlobs|" + orgID, PkeyPrefix: true})
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if part := bodyStr(ge, "envkeyIdPart"); part != "" {
				res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
					db.Scope{Pkey: "envkey|" + part})
			}
		}
		return res, nil
	},
}

// RemoveUser handles REMOVE_USER: removes or deactivates a user (self-removal or
// org_manage_users over the target's role).
var RemoveUser = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canRemoveFromOrg(graph.NewCtx(g), c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		ids := graph.ExpandDeleteUserIDs(g, []string{p.Id})
		ctx := graph.NewCtx(g)
		for _, id := range ids {
			ctx.DeleteUserGraph(id, now)
		}
		res.Items = db.Merge(res.Items, graph.DeleteUsersItems(c.OrgID(), ids))
		return res, nil
	},
}

// canRemoveFromOrg mirrors authz.canRemoveFromOrg.
func canRemoveFromOrg(ctx *graph.Ctx, currentUserID, targetUserID string) bool {
	if !ctx.CanManageOrgUser(currentUserID, targetUserID) &&
		!(currentUserID == targetUserID && ctx.CanAuthorize(currentUserID)) {
		return false
	}
	target := ctx.G[targetUserID]
	if target == nil {
		return false
	}
	role := ctx.G[bodyStr(target, "orgRoleId")]
	if role == nil {
		return false
	}
	if isDefault, _ := role.Body["isDefault"].(bool); isDefault &&
		bodyStr(role, "defaultName") == "Org Owner" &&
		(graph.BodyBool(target, "isCreator") || graph.Nonzero(target.Body["inviteAcceptedAt"])) {
		owners := 0
		for _, u := range graph.GraphTypes(ctx.G)["orgUsers"] {
			if graph.ActiveOrgUser(u) && bodyStr(u, "orgRoleId") == bodyStr(role, "id") {
				owners++
			}
		}
		if owners == 1 {
			return false
		}
	}
	return true
}

// UpdateUserRole handles UPDATE_USER_ROLE: changes the target's org role, drops
// grants/groups when switching to an auto-app-role, removes orphaned local keys,
// and drops the recovery key when the role loses org_generate_recovery_key.
var UpdateUserRole = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id        string `json:"id"`
			OrgRoleId string `json:"orgRoleId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canUpdateUserRole(graph.NewCtx(g), g, c.UserID(), p.Id, p.OrgRoleId) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id        string `json:"id"`
			OrgRoleId string `json:"orgRoleId"`
			// handler.ts runs getEnvParamsTransactionItems for every graph
			// action that carries keys/blobs; a role upgrade to a role with env
			// access re-encrypts the org's envs for the target's device here.
			Keys  *blob.EnvKeys                   `json:"keys"`
			Blobs map[string]*blob.EnvParentBlobs `json:"blobs"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		byType := graph.GraphTypes(g)
		target := g[p.Id]
		oldRole := g[bodyStr(target, "orgRoleId")]
		newRole := g[p.OrgRoleId]

		// encrypted-key set-diff: keys the target no longer needs after the
		// role change are hard-deleted (handler.ts getCurrentEncryptedKeys)
		var beforeKeys blob.KeySet
		if c.Prev != nil {
			beforeKeys = blob.CurrentKeys(c.Prev, c.OrgID(), []string{p.Id}, now)
		}

		var deleteIDs []string
		if bodyStr(oldRole, "autoAppRoleId") == "" && bodyStr(newRole, "autoAppRoleId") != "" {
			for _, grant := range byType["appUserGrants"] {
				if bodyStr(grant, "userId") == p.Id {
					deleteIDs = append(deleteIDs, bodyStr(grant, "id"))
				}
			}
			for _, m := range byType["groupMemberships"] {
				if bodyStr(m, "objectId") == p.Id {
					deleteIDs = append(deleteIDs, bodyStr(m, "id"))
				}
			}
			for _, ag := range byType["appGroupUsers"] {
				if bodyStr(ag, "userId") == p.Id {
					deleteIDs = append(deleteIDs, bodyStr(ag, "id"))
				}
			}
		}

		next := graph.Replace(g, p.Id)
		next.Body["orgRoleId"] = p.OrgRoleId
		next.Body["orgRoleUpdatedAt"] = now
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		g[p.Id] = next

		// orphaned local keys: keys whose app is no longer accessible
		for _, lk := range byType["localKeys"] {
			if bodyStr(lk, "userId") != p.Id {
				continue
			}
			if graph.NewCtx(g).AppRoleForUser(bodyStr(lk, "appId"), p.Id) == nil {
				deleteIDs = append(deleteIDs, bodyStr(lk, "id"))
			}
		}
		if oldPerms := graph.NewCtx(g).OrgPermissions(bodyStr(oldRole, "id")); oldPerms["org_generate_recovery_key"] &&
			!graph.NewCtx(g).OrgPermissions(p.OrgRoleId)["org_generate_recovery_key"] {
			for _, rk := range byType["recoveryKeys"] {
				if bodyStr(rk, "userId") == p.Id && rk.DeletedAt == nil {
					deleteIDs = append(deleteIDs, bodyStr(rk, "id"))
				}
			}
		}
		graph.DeleteGraphObjects(g, deleteIDs, now)
		if beforeKeys != nil {
			after := blob.CurrentKeys(g, c.OrgID(), []string{p.Id}, now)
			res.Items = db.Merge(res.Items, blob.DiffKeys(c.OrgID(), beforeKeys, after))
		}
		// keys/blobs ride with the generic env-params step (graphaction),
		// against this updated graph, as handler.ts does for every graph action
		return res, nil
	},
}

// canUpdateUserRole mirrors authz.canUpdateUserRole.
func canUpdateUserRole(ctx *graph.Ctx, g map[string]*db.Object, currentUserID, targetID, newOrgRoleID string) bool {
	_, currentRole, ok := ctx.AuthorizeActiveUser(currentUserID)
	if !ok {
		return false
	}
	target := g[targetID]
	if target == nil {
		return false
	}
	newRole := g[newOrgRoleID]
	if newRole == nil || bodyStr(newRole, "type") != "orgRole" {
		return false
	}
	managePerm := "org_manage_users"
	if bodyStr(target, "type") == "cliUser" {
		managePerm = "org_manage_cli_users"
	}
	perms := ctx.OrgPermissions(bodyStr(currentRole, "id"))
	allManage, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
	allInvite, _ := currentRole.Body["canInviteAllOrgRoles"].(bool)
	oldRole := bodyStr(target, "orgRoleId")
	can := perms[managePerm] &&
		(allManage || listHas(currentRole.Body["canManageOrgRoleIds"], oldRole)) &&
		(allManage || listHas(currentRole.Body["canManageOrgRoleIds"], newOrgRoleID) ||
			allInvite || listHas(currentRole.Body["canInviteOrgRoleIds"], newOrgRoleID))
	if !can {
		return false
	}
	// cannot remove the last remaining human owner
	if bodyStr(target, "type") == "orgUser" &&
		(graph.BodyBool(target, "isCreator") || graph.Nonzero(target.Body["inviteAcceptedAt"])) {
		role := g[oldRole]
		if role == nil {
			return false
		}
		if isDefault, _ := role.Body["isDefault"].(bool); isDefault &&
			bodyStr(role, "defaultName") == "Org Owner" {
			owners := 0
			for _, u := range graph.GraphTypes(g)["orgUsers"] {
				if graph.ActiveOrgUser(u) && bodyStr(u, "orgRoleId") == bodyStr(role, "id") {
					owners++
				}
			}
			if owners == 1 {
				return false
			}
		}
	}
	return true
}

func listHas(v any, want string) bool {
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok && s == want {
			return true
		}
	}
	return false
}

// StartedOrgImport handles STARTED_ORG_IMPORT: marks the org as importing.
// The community fork has no billing/v1 lifecycle side effects.
var StartedOrgImport = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_archive_import_export") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		org := graph.Replace(g, c.OrgID())
		org.Body["startedOrgImportAt"] = now
		delete(org.Body, "finishedOrgImportAt")
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}

// FinishedOrgImport handles FINISHED_ORG_IMPORT.
var FinishedOrgImport = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_archive_import_export") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		org := graph.Replace(g, c.OrgID())
		org.Body["finishedOrgImportAt"] = now
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}
