// Package blocks ports the block graph actions.
package blocks

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// CreateBlock handles CREATE_BLOCK: the block plus one environment per default
// environment role (defaultAllBlocks, where CREATE_APP uses defaultAllApps).
var CreateBlock = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "blocks_create") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		orgID := c.OrgID()
		blockID := uid.New()

		blockBody := map[string]any{
			"type": "block", "id": blockID,
			"localsUpdatedAtByUserId":      map[string]any{},
			"localsEncryptedBy":            map[string]any{},
			"localsReencryptionRequiredAt": map[string]any{},
			"createdAt":                    now,
			"updatedAt":                    now,
		}
		for _, k := range []string{"name", "settings", "importId"} {
			if v, ok := p[k]; ok {
				blockBody[k] = v
			}
		}
		graph.Put(g, graphkey.Block(orgID, blockID), blockBody, now)

		for _, role := range graph.GraphTypes(g)["environmentRoles"] {
			if !bodyBool(role, "defaultAllBlocks") {
				continue
			}
			id := uid.New()
			graph.Put(g, graphkey.Environment(orgID, blockID, id), map[string]any{
				"type": "environment", "id": id,
				"envParentId":          blockID,
				"environmentRoleId":    role.Body["id"],
				"isSub":                false,
				"settings":             map[string]any{},
				"createdAt":            now,
				"updatedAt":            now,
				"upgradedCrypto-2.1.0": true,
			}, now)
		}
		return res, nil
	},
}

func bodyBool(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}
