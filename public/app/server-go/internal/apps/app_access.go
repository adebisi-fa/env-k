package apps

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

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
	if app == nil || !ctx.EnvParentPermissions(appID, userID)["app_manage_users"] {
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

		// the client pre-encrypts the shared envs for the grantee's devices
		if p.Keys != nil && len(p.Keys.Users) > 0 {
			encByID := c.Auth.DeviceID()
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: c.OrgID(), UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "GRANT_APP_ACCESS",
				EncryptedByID: encByID, SkipTargetChecks: true}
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
		if !ctx.EnvParentPermissions(appID, c.UserID())["app_manage_users"] &&
			!ctx.EnvParentPermissions(appID, c.UserID())["app_manage_cli_users"] {
			return api.Err("Unauthorized", 403)
		}
		target := g[bodyStr(grant, "userId")]
		if target == nil {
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
		graph.DeleteGraphObjects(g, []string{p.Id}, now)

		// drop the removed user's keys for the app and its connected blocks
		// (the TS encryptedKeysScope set-diff, scoped to this grant)
		targetUserID := bodyStr(grant, "userId")
		appID := bodyStr(grant, "appId")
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
		return res, nil
	},
}
