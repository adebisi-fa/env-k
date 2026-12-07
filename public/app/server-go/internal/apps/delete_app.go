package apps

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// DeleteApp handles DELETE_APP: soft-deletes the app and every association it
// owns, and hard-deletes its encrypted keys/blobs.
//
// ponytail: the encryptedKeysScope set-diff (cross-user key cleanup for
// connected blocks) is deferred; the app's own env/changeset rows are deleted
// by the scopes below. Add the set-diff when a delete spans connected blocks.
var DeleteApp = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "apps_delete") {
			return api.Err("Unauthorized", 403)
		}
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "app" {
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
		byType := graph.GraphTypes(g)
		var ids []string
		ids = append(ids, p.Id)
		for _, group := range byType["appUserGrants"] {
			if bodyStr(group, "appId") == p.Id {
				ids = append(ids, bodyStr(group, "id"))
			}
		}
		for _, group := range byType["appBlocks"] {
			if bodyStr(group, "appId") == p.Id {
				ids = append(ids, bodyStr(group, "id"))
			}
		}
		deletedServerEnvkeys := 0
		for _, ge := range byType["generatedEnvkeys"] {
			if bodyStr(ge, "appId") == p.Id && ge.DeletedAt == nil {
				ids = append(ids, bodyStr(ge, "id"))
				if bodyStr(ge, "keyableParentType") == "server" {
					deletedServerEnvkeys++
				}
			}
		}
		for _, t := range []string{"localKeys", "servers", "includedAppRoles", "appUserGroups", "appBlockGroups"} {
			for _, o := range byType[t] {
				if bodyStr(o, "appId") == p.Id {
					ids = append(ids, bodyStr(o, "id"))
				}
			}
		}
		for _, m := range byType["groupMemberships"] {
			if bodyStr(m, "objectId") == p.Id {
				ids = append(ids, bodyStr(m, "id"))
			}
		}
		for _, e := range byType["environments"] {
			if bodyStr(e, "envParentId") == p.Id {
				ids = append(ids, bodyStr(e, "id"))
			}
		}
		graph.DeleteGraphObjects(g, ids, now)

		if deletedServerEnvkeys > 0 {
			org := graph.Replace(g, c.OrgID())
			n, _ := org.Body["serverEnvkeyCount"].(float64)
			org.Body["serverEnvkeyCount"] = int64(n) - int64(deletedServerEnvkeys)
			org.Body["updatedAt"] = now
			org.UpdatedAt = now
			g[c.OrgID()] = org
		}

		orgID := c.OrgID()
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "encryptedBlobs|" + orgID, Scope: "env|" + p.Id},
			{Pkey: "encryptedBlobs|" + orgID, Scope: "changeset|" + p.Id},
			{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true, Scope: "env|" + p.Id},
			{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true, Scope: "changeset|" + p.Id},
		}
		return res, nil
	},
}
