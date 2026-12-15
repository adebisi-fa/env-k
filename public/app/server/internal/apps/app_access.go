package apps

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// userKeyDiff mirrors handler.ts's getCurrentEncryptedKeys set-diff for the
// action's affected users: hard-delete user-device key rows they lost.
func userKeyDiff(c *api.Context, g map[string]*db.Object, userIDs []string) db.ObjectTransactionItems {
	if c.Prev == nil || c.OrgID() == "" || len(userIDs) == 0 {
		return db.ObjectTransactionItems{}
	}
	before := blob.CurrentKeys(c.Prev, c.OrgID(), userIDs, c.Now)
	after := blob.CurrentKeys(g, c.OrgID(), userIDs, c.Now)
	return blob.DiffKeys(c.OrgID(), before, after)
}

func allUserIDs(graphs ...map[string]*db.Object) []string {
	ids := map[string]bool{}
	for _, g := range graphs {
		byType := graph.GraphTypes(g)
		for _, list := range [][]*db.Object{byType["orgUsers"], byType["cliUsers"]} {
			for _, u := range list {
				ids[bodyStr(u, "id")] = true
			}
		}
	}
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	return out
}

// includedAppRole checks an appRole is included on the app.
func includedAppRole(g map[string]*db.Object, appID, appRoleID string) bool {
	for _, r := range graph.GraphTypes(g)["includedAppRoles"] {
		if bodyStr(r, "appId") == appID && bodyStr(r, "appRoleId") == appRoleID {
			return true
		}
	}
	return false
}

// listHas reports whether a JSON string list contains want.
func listHas(v any, want string) bool {
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok && s == want {
			return true
		}
	}
	return false
}

// canGrantAppRoleToOrgRole mirrors canGrantAppRoleToOrgRole.
func canGrantAppRoleToOrgRole(ctx *graph.Ctx, g map[string]*db.Object, userID, appID, appRoleID, orgRoleID string) bool {
	app := g[appID]
	if app == nil || bodyStr(app, "type") != "app" {
		return false
	}
	appPerms := ctx.EnvParentPermissions(appID, userID)
	if !appPerms["app_manage_users"] && !appPerms["app_manage_cli_users"] {
		return false
	}
	appRole := g[appRoleID]
	included := includedAppRole(g, appID, appRoleID)
	currentAppRole := ctx.AppRoleForUser(appID, userID)
	orgRole := g[orgRoleID]
	if appRole == nil || currentAppRole == nil || !included || orgRole == nil {
		return false
	}
	if bodyStr(orgRole, "autoAppRoleId") != "" {
		return false
	}
	allApps, _ := appRole.Body["defaultAllApps"].(bool)
	if !allApps && !included {
		return false
	}
	return listHas(currentAppRole.Body["canManageAppRoleIds"], appRoleID)
}

// GrantAppAccess handles GRANT_APP_ACCESS: replaces any existing grant with a new
// role for the target user.
//
// ponytail: the encryptedKeysScope set-diff is deferred (see DeleteApp); the
// graph change and grant row are exact.
var GrantAppAccess = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			AppId     string `json:"appId"`
			UserId    string `json:"userId"`
			AppRoleId string `json:"appRoleId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		target := g[p.UserId]
		if target == nil {
			return api.Err("Unauthorized", 403)
		}
		if !canGrantAppRoleToOrgRole(ctx, g, c.UserID(), p.AppId, p.AppRoleId, bodyStr(target, "orgRoleId")) {
			return api.Err("Unauthorized", 403)
		}
		current := ctx.AppRoleForUser(p.AppId, c.UserID())
		if current == nil {
			return api.Err("Unauthorized", 403)
		}
		existing := ctx.AppRoleForUser(p.AppId, p.UserId)
		if existing != nil {
			if bodyStr(existing, "id") == p.AppRoleId {
				return api.Err("Unauthorized", 403)
			}
			if !listHas(current.Body["canManageAppRoleIds"], bodyStr(existing, "id")) {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			AppId     string        `json:"appId"`
			UserId    string        `json:"userId"`
			AppRoleId string        `json:"appRoleId"`
			ImportId  string        `json:"importId"`
			Keys      *blob.EnvKeys `json:"keys"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if existing := graph.NewCtx(g).AppUserGrants[p.UserId+"|"+p.AppId]; existing != nil {
			graph.DeleteGraphObjects(g, []string{bodyStr(existing, "id")}, now)
		}
		id := uid.New()
		body := map[string]any{
			"type": "appUserGrant", "id": id,
			"appId": p.AppId, "appRoleId": p.AppRoleId, "userId": p.UserId,
			"createdAt": now, "updatedAt": now,
		}
		if p.ImportId != "" {
			body["importId"] = p.ImportId
		}
		graph.Put(g, graphkey.AppUserGrant(c.OrgID(), p.AppId, p.UserId, id), body, now)
		res.HandlerContext = map[string]any{"type": "GRANT_APP_ACCESS", "createdId": id}
		res.Items = db.Merge(res.Items, userKeyDiff(c, g, []string{p.UserId}))

		// the client pre-encrypts the shared envs for the grantee's devices
		if p.Keys != nil && len(p.Keys.Users) > 0 {
			// GRANT_APP_ACCESS's encryptedKeysScope is the granted app plus its
			// connected blocks, for the grantee only. Enforce it here: the
			// generic authorizer would otherwise accept key rows for any user
			// or app the caller can write.
			allowedParents := map[string]bool{p.AppId: true}
			for _, b := range graph.NewCtx(g).ConnectedBlocksForApp(p.AppId) {
				if id, ok := b.Body["id"].(string); ok {
					allowedParents[id] = true
				}
			}
			for userID, devices := range p.Keys.Users {
				if userID != p.UserId {
					return res, api.Err("Unauthorized", 403)
				}
				for _, envParents := range devices {
					for envParentID := range envParents {
						if !allowedParents[envParentID] {
							return res, api.Err("Unauthorized", 403)
						}
					}
				}
			}
			encByID := c.Auth.EncryptedByID()
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: c.OrgID(), UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "GRANT_APP_ACCESS",
				EncryptedByID: encByID}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("GRANT_APP_ACCESS", c.OrgID(), encByID, p.Keys.Users, ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}
		return res, nil
	},
}

// RemoveAppAccess handles REMOVE_APP_ACCESS: soft-deletes one appUserGrant.
var RemoveAppAccess = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		grant := g[p.Id]
		if grant == nil || bodyStr(grant, "type") != "appUserGrant" {
			return api.Err("Unauthorized", 403)
		}
		appID := bodyStr(grant, "appId")
		perms := ctx.EnvParentPermissions(appID, c.UserID())
		target := g[bodyStr(grant, "userId")]
		if target == nil {
			return api.Err("Unauthorized", 403)
		}
		targetPerm := "app_manage_users"
		if bodyStr(target, "type") == "cliUser" {
			targetPerm = "app_manage_cli_users"
		}
		if !perms[targetPerm] {
			return api.Err("Unauthorized", 403)
		}
		currentAppRole := ctx.AppRoleForUser(appID, c.UserID())
		targetAppRole := g[bodyStr(grant, "appRoleId")]
		if currentAppRole == nil || targetAppRole == nil {
			return api.Err("Unauthorized", 403)
		}
		orgRole := g[bodyStr(target, "orgRoleId")]
		if orgRole == nil || bodyStr(orgRole, "autoAppRoleId") != "" {
			return api.Err("Unauthorized", 403)
		}
		if !listHas(currentAppRole.Body["canManageAppRoleIds"], bodyStr(targetAppRole, "id")) {
			// an inviter may remove the access they granted, if their roles still
			// permit inviting the target's role
			isInviter := bodyStr(target, "invitedById") == c.UserID()
			if bodyStr(target, "type") == "cliUser" {
				isInviter = bodyStr(target, "creatorId") == c.UserID()
			}
			currentRole := g[bodyStr(g[c.UserID()], "orgRoleId")]
			allInvite := false
			if currentRole != nil {
				allInvite, _ = currentRole.Body["canInviteAllOrgRoles"].(bool)
			}
			inviterOK := isInviter && currentRole != nil && perms["app_manage_users"] &&
				ctx.HasOrgPermission(c.UserID(), "org_invite_users_to_permitted_apps") &&
				(allInvite || listHas(currentRole.Body["canInviteOrgRoleIds"], bodyStr(orgRole, "id"))) &&
				listHas(currentAppRole.Body["canInviteAppRoleIds"], bodyStr(targetAppRole, "id"))
			if !inviterOK {
				return api.Err("Unauthorized", 403)
			}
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
		grant := g[p.Id]
		targetUserID := bodyStr(grant, "userId")
		appID := bodyStr(grant, "appId")
		// TS also removes the user's local keys for this app and the generated
		// envkeys built on them
		deleteIDs := []string{p.Id}
		localKeyIDs := map[string]bool{}
		for _, lk := range graph.GraphTypes(g)["localKeys"] {
			if bodyStr(lk, "appId") == appID && bodyStr(lk, "userId") == targetUserID &&
				lk.DeletedAt == nil {
				deleteIDs = append(deleteIDs, bodyStr(lk, "id"))
				localKeyIDs[bodyStr(lk, "id")] = true
			}
		}
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if localKeyIDs[bodyStr(ge, "keyableParentId")] && ge.DeletedAt == nil {
				deleteIDs = append(deleteIDs, bodyStr(ge, "id"))
				res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
					db.Scope{Pkey: "envkey|" + bodyStr(ge, "envkeyIdPart")})
			}
		}
		graph.DeleteGraphObjects(g, deleteIDs, now)

		// drop the removed user's keys for the app and its connected blocks
		// (the TS encryptedKeysScope set-diff, scoped to this grant)
		envParents := []string{appID}
		for _, b := range graph.NewCtx(g).ConnectedBlocksForApp(appID) {
			envParents = append(envParents, bodyStr(b, "id"))
		}
		var devices []string
		if targetUser := g[targetUserID]; bodyStr(targetUser, "type") == "cliUser" {
			devices = []string{"cli"}
		} else {
			for _, d := range graph.GraphTypes(g)["orgUserDevices"] {
				if bodyStr(d, "userId") == targetUserID && d.DeletedAt == nil {
					devices = append(devices, bodyStr(d, "id"))
				}
			}
		}
		for _, deviceID := range devices {
			pkey := blob.UserEncryptedKeyPkey(c.OrgID(), targetUserID, deviceID)
			for _, ep := range envParents {
				res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
					db.Scope{Pkey: pkey, Scope: "env|" + ep},
					db.Scope{Pkey: pkey, Scope: "changeset|" + ep})
			}
		}
		res.Items = db.Merge(res.Items, userKeyDiff(c, g, []string{targetUserID}))
		return res, nil
	},
}
