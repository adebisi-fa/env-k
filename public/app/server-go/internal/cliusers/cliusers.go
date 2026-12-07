// Package cliusers ports the CLI-user admin actions (create/rename/delete) and
// the cli-user lookup rows.
package cliusers

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/crypto"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

type appGrant struct {
	AppId     string `json:"appId"`
	AppRoleId string `json:"appRoleId"`
}

type createPayload struct {
	Name              string          `json:"name"`
	OrgRoleId         string          `json:"orgRoleId"`
	Pubkey            json.RawMessage `json:"pubkey"`
	EncryptedPrivkey  json.RawMessage `json:"encryptedPrivkey"`
	CliKeyIdPart      string          `json:"cliKeyIdPart"`
	SignedTrustedRoot json.RawMessage `json:"signedTrustedRoot"`
	ImportId          string          `json:"importId"`
	AppUserGrants     []appGrant      `json:"appUserGrants"`
	Keys              *blob.EnvKeys   `json:"keys"`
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

// canCreate mirrors authz.canCreateCliUser.
func canCreate(ctx *graph.Ctx, g map[string]*db.Object, currentUserID string, p createPayload) bool {
	user := g[currentUserID]
	if user == nil || bodyStr(user, "type") != "orgUser" {
		return false
	}
	currentRole := g[bodyStr(user, "orgRoleId")]
	targetRole := g[p.OrgRoleId]
	if currentRole == nil || targetRole == nil || bodyStr(targetRole, "type") != "orgRole" ||
		!graph.BodyBool(targetRole, "canHaveCliUsers") {
		return false
	}
	perms := ctx.OrgPermissions(bodyStr(currentRole, "id"))
	allowedPerm := perms["org_manage_cli_users"] ||
		(perms["org_create_cli_users_for_permitted_apps"] && len(p.AppUserGrants) > 0)
	allInvite, _ := currentRole.Body["canInviteAllOrgRoles"].(bool)
	if !allowedPerm || !(allInvite || listHas(currentRole.Body["canInviteOrgRoleIds"], p.OrgRoleId)) {
		return false
	}
	for _, grant := range p.AppUserGrants {
		currentAppRole := ctx.AppRoleForUser(grant.AppId, currentUserID)
		targetAppRole := g[grant.AppRoleId]
		if currentAppRole == nil ||
			!ctx.EnvParentPermissions(grant.AppId, currentUserID)["app_manage_cli_users"] ||
			targetAppRole == nil || !graph.BodyBool(targetAppRole, "canHaveCliUsers") ||
			!listHas(currentAppRole.Body["canInviteAppRoleIds"], bodyStr(targetAppRole, "id")) {
			return false
		}
	}
	return true
}

// CreateCliUser handles CREATE_CLI_USER: the cliUser object, its cli-key pointer
// row, app grants, and the env material encrypted for it (keys.newDevice).
var CreateCliUser = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p createPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canCreate(graph.NewCtx(g), g, c.UserID(), p) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p createPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		orgID := c.OrgID()
		id := uid.New()
		body := map[string]any{
			"type": "cliUser", "id": id,
			"name": p.Name, "orgRoleId": p.OrgRoleId,
			"pubkey": p.Pubkey, "pubkeyId": crypto.GetPubkeyHashRaw(p.Pubkey),
			"creatorId": c.UserID(), "creatorDeviceId": c.Auth.DeviceID(),
			"signedById": c.Auth.DeviceID(), "pubkeyUpdatedAt": now,
			"orgRoleUpdatedAt": now, "createdAt": now, "updatedAt": now,
		}
		if len(p.SignedTrustedRoot) > 0 {
			body["signedTrustedRoot"] = p.SignedTrustedRoot
			body["trustedRootUpdatedAt"] = now
		}
		if len(p.EncryptedPrivkey) > 0 {
			body["encryptedPrivkey"] = p.EncryptedPrivkey
		}
		if p.ImportId != "" {
			body["importId"] = p.ImportId
		}
		graph.Put(g, graphkey.CliUser(orgID, id), body, now)

		res.Items.Puts = append(res.Items.Puts, db.Put{
			Pkey: "cliUser|" + p.CliKeyIdPart, Skey: "cliUserPointer",
			CreatedAt: now, UpdatedAt: now,
			Body: map[string]any{"type": "cliUserPointer", "orgId": orgID,
				"userId": id, "createdAt": now, "updatedAt": now},
		})
		for _, grant := range p.AppUserGrants {
			grantID := uid.New()
			graph.Put(g, graphkey.AppUserGrant(orgID, grant.AppId, id, grantID), map[string]any{
				"type": "appUserGrant", "id": grantID,
				"appId": grant.AppId, "appRoleId": grant.AppRoleId, "userId": id,
				"createdAt": now, "updatedAt": now,
			}, now)
		}
		res.HandlerContext = map[string]any{"type": "CREATE_CLI_USER", "createdId": id}

		if p.Keys != nil && p.Keys.NewDevice != nil {
			encByID := c.Auth.DeviceID()
			ep := &blob.EnvParams{Keys: p.Keys}
			a := &blob.EnvAuthInfo{OrgID: orgID, UserID: c.UserID(),
				OrgPermissions: c.Auth.OrgPermissions, Action: "CREATE_CLI_USER",
				NewDeviceUser: id, EncryptedByID: encByID, SkipTargetChecks: true}
			if err := blob.AuthorizeEnvsUpdate(graph.NewCtx(g), a, ep); err != nil {
				return res, err
			}
			items, err := blob.EnvParamsItems("CREATE_CLI_USER", orgID, encByID,
				map[string]map[string]map[string]*blob.DeviceEnvParams{id: {"cli": p.Keys.NewDevice}},
				ep, g, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}
		return res, nil
	},
}

// canManage mirrors authz.canManageCliUser.
func canManage(ctx *graph.Ctx, g map[string]*db.Object, currentUserID, cliUserID string) bool {
	_, currentRole, ok := ctx.AuthorizeActiveUser(currentUserID)
	if !ok {
		return false
	}
	cliUser, _, ok := ctx.AuthorizeActiveUser(cliUserID)
	if !ok || bodyStr(cliUser, "type") != "cliUser" {
		return false
	}
	perms := ctx.OrgPermissions(bodyStr(currentRole, "id"))
	cliRole := bodyStr(cliUser, "orgRoleId")
	allInvite, _ := currentRole.Body["canInviteAllOrgRoles"].(bool)
	allManage, _ := currentRole.Body["canManageAllOrgRoles"].(bool)
	if perms["org_manage_cli_users"] &&
		(allInvite || allManage ||
			listHas(currentRole.Body["canInviteOrgRoleIds"], cliRole) ||
			listHas(currentRole.Body["canManageOrgRoleIds"], cliRole)) {
		return true
	}
	if perms["org_create_cli_users_for_permitted_apps"] &&
		bodyStr(cliUser, "creatorId") == currentUserID &&
		(allInvite || listHas(currentRole.Body["canInviteOrgRoleIds"], cliRole)) {
		for _, app := range graph.GraphTypes(g)["apps"] {
			targetAppRole := ctx.AppRoleForUser(bodyStr(app, "id"), cliUserID)
			currentAppRole := ctx.AppRoleForUser(bodyStr(app, "id"), currentUserID)
			if targetAppRole == nil {
				continue
			}
			if currentAppRole == nil ||
				!ctx.EnvParentPermissions(bodyStr(app, "id"), currentUserID)["app_manage_cli_users"] ||
				!listHas(currentAppRole.Body["canInviteAppRoleIds"], bodyStr(targetAppRole, "id")) {
				return false
			}
		}
		return true
	}
	return false
}

// RenameCliUser handles RENAME_CLI_USER.
var RenameCliUser = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canManage(graph.NewCtx(g), g, c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		user := graph.Replace(g, p.Id)
		user.Body["name"] = p.Name
		user.Body["updatedAt"] = now
		user.UpdatedAt = now
		g[p.Id] = user
		return res, nil
	},
}

// DeleteCliUser handles DELETE_CLI_USER.
var DeleteCliUser = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canManage(graph.NewCtx(g), g, c.UserID(), p.Id) {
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

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

// AuthenticateCliKey handles AUTHENTICATE_CLI_KEY (unauthenticated): resolves
// the cli-key pointer to its cliUser and answers with that user's graph.
func AuthenticateCliKey(c *api.Context) (any, db.ObjectTransactionItems, error) {
	var p struct {
		CliKeyIdPart string `json:"cliKeyIdPart"`
	}
	if err := json.Unmarshal(c.Action.Payload, &p); err != nil {
		return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
	}
	pointer, err := db.GetDB(c.Ctx, c.Tx, db.DbKey{
		Pkey: "cliUser|" + p.CliKeyIdPart, Skey: "cliUserPointer"}, nil, "")
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	if pointer == nil {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	orgID := bodyStr(pointer, "orgId")
	userID := bodyStr(pointer, "userId")
	g, err := graph.GetOrgGraph(c.Ctx, c.Tx, orgID)
	if err != nil {
		return nil, db.ObjectTransactionItems{}, err
	}
	cliUser := g[userID]
	if cliUser == nil || bodyStr(cliUser, "type") != "cliUser" ||
		graph.Nonzero(cliUser.Body["deactivatedAt"]) {
		return nil, db.ObjectTransactionItems{}, api.Err("not found", 404)
	}
	license := map[string]any{}
	raw, _ := json.Marshal(auth.CommunityLicense(c.Env.NodeEnv))
	json.Unmarshal(raw, &license)
	userGraph := graph.GetApiUserGraph(g, orgID, userID, "", license)

	resp := map[string]any{
		"type": "authenticateCliKeyResult", "orgId": orgID, "userId": userID,
		"graph": userGraph, "graphUpdatedAt": graphUpdatedAt(g[orgID]),
		"timestamp": c.Now, "name": cliUser.Body["name"],
		"hostType": "self-hosted", "deploymentTag": c.Env.DeploymentTag,
	}
	for _, k := range []string{"signedTrustedRoot", "encryptedPrivkey"} {
		if v, ok := cliUser.Body[k]; ok {
			resp[k] = v
		}
	}
	return resp, db.ObjectTransactionItems{}, nil
}

func graphUpdatedAt(org *db.Object) int64 {
	if org == nil {
		return 0
	}
	switch v := org.Body["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
