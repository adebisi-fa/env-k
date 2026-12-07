// Package apps ports the app graph actions.
package apps

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// CreateApp handles CREATE_APP: the app plus one environment per default
// environment role and one includedAppRole per default app role.
var CreateApp = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "apps_create") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (db.ObjectTransactionItems, error) {
		var items db.ObjectTransactionItems
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			return items, api.Err("invalid payload", 400)
		}
		orgID, _ := c.Auth.Org.Body["id"].(string)
		appID := uid.New()

		byType := graph.GraphTypes(g)

		appBody := map[string]any{
			"type": "app", "id": appID,
			"localsUpdatedAtByUserId":      map[string]any{},
			"localsEncryptedBy":            map[string]any{},
			"localsReencryptionRequiredAt": map[string]any{},
			"createdAt":                    now,
			"updatedAt":                    now,
		}
		for _, k := range []string{"name", "settings", "importId"} {
			if v, ok := p[k]; ok {
				appBody[k] = v
			}
		}
		graph.Put(g, graphkey.App(orgID, appID), appBody, now)

		for _, role := range byType["environmentRoles"] {
			if !bodyBool(role, "defaultAllApps") {
				continue
			}
			id := uid.New()
			graph.Put(g, graphkey.Environment(orgID, appID, id), map[string]any{
				"type": "environment", "id": id,
				"envParentId":          appID,
				"environmentRoleId":    role.Body["id"],
				"isSub":                false,
				"settings":             map[string]any{},
				"createdAt":            now,
				"updatedAt":            now,
				"upgradedCrypto-2.1.0": true,
			}, now)
		}

		for _, role := range byType["appRoles"] {
			if !bodyBool(role, "defaultAllApps") {
				continue
			}
			id := uid.New()
			graph.Put(g, graphkey.IncludedAppRole(orgID, appID, id), map[string]any{
				"type": "includedAppRole", "id": id,
				"appId":     appID,
				"appRoleId": role.Body["id"],
				"createdAt": now,
				"updatedAt": now,
			}, now)
		}
		return items, nil
	},
}

func bodyBool(o *db.Object, k string) bool {
	v, _ := o.Body[k].(bool)
	return v
}
