package envs

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/blob"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
)

// DeleteServer handles DELETE_SERVER.
var DeleteServer = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanDeleteServer(c.UserID(), p.Id) {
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
		server := g[p.Id]
		if server == nil {
			return res, api.Err("Unauthorized", 403)
		}
		ctx := graph.NewCtx(g)
		var generatedEnvkey *db.Object
		if list := ctx.DeleteKeyableParentAssociations(p.Id); len(list) > 0 {
			generatedEnvkey = list[0]
		}
		res.LogTargets = envLogTargets(g, bodyStrOf(server, "environmentId"), p.Id)
		graph.DeleteKeyableParentGraph(g, p.Id, now)
		if generatedEnvkey != nil {
			id := bodyStrOf(generatedEnvkey, "id")
			res.Items.HardDeleteScopes = []db.Scope{
				{Pkey: "envkey|" + bodyStrOf(generatedEnvkey, "envkeyIdPart")},
			}
			res.ClearEnvkeySockets = []api.EnvkeySocketClear{{
				OrgID: c.OrgID(), GeneratedEnvkeyID: id,
			}}
		}
		return res, nil
	},
}

// RevokeKey handles REVOKE_KEY: delete a generated envkey and its key rows.
var RevokeKey = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanRevokeKey(c.UserID(), p.Id) {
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
		ge := g[p.Id]
		if ge == nil {
			return res, api.Err("Unauthorized", 403)
		}
		kp := g[bodyStrOf(ge, "keyableParentId")]
		if kp == nil {
			return res, api.Err("Unauthorized", 403)
		}
		env := g[bodyStrOf(kp, "environmentId")]
		if env == nil {
			return res, api.Err("Unauthorized", 403)
		}
		targets := []string{
			bodyStrOf(ge, "id"), bodyStrOf(ge, "keyableParentId"),
			bodyStrOf(env, "envParentId"), bodyStrOf(env, "environmentRoleId"),
		}
		if bodyStrOf(kp, "type") == "localKey" {
			targets = append(targets, "locals")
		} else if bodyBoolOf(env, "isSub") {
			targets = append(targets, graph.EnvironmentCompositeID(env))
		}
		res.LogTargets = targets
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "envkey|" + bodyStrOf(ge, "envkeyIdPart")},
		}
		res.ClearEnvkeySockets = []api.EnvkeySocketClear{{
			OrgID: c.OrgID(), GeneratedEnvkeyID: bodyStrOf(ge, "id"),
		}}
		graph.DeleteGraphObjects(g, []string{p.Id}, now)
		return res, nil
	},
}

// ReencryptEnvs handles REENCRYPT_ENVS: clear re-encryption markers on the
// environments/locals present in the payload; the generic env-params block then
// stores the rotated keys/blobs.
var ReencryptEnvs = graphaction.Handler{
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Blobs map[string]*blob.EnvParentBlobs `json:"blobs"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if p.Blobs != nil {
			setEnvsUpdatedFields(c, g, p.Blobs, c.Auth.EncryptedByID(), now)
		}
		for envParentID, pb := range p.Blobs {
			if pb == nil {
				continue
			}
			for envID, update := range pb.Environments {
				if update == nil || update.Env == nil || g[envID] == nil {
					continue
				}
				env := g[envID]
				if bodyNum(env, "reencryptionRequiredAt") == 0 {
					continue
				}
				next := graph.Replace(g, envID)
				delete(next.Body, "reencryptionRequiredAt")
				next.Body["updatedAt"] = now
				next.UpdatedAt = now
				g[envID] = next
			}
			if len(pb.Locals) == 0 || g[envParentID] == nil {
				continue
			}
			for localsUserID := range pb.Locals {
				envParent := g[envParentID]
				flags, _ := envParent.Body["localsReencryptionRequiredAt"].(map[string]any)
				if !truthy(flags[localsUserID]) {
					continue
				}
				next := graph.Replace(g, envParentID)
				nextFlags, _ := next.Body["localsReencryptionRequiredAt"].(map[string]any)
				delete(nextFlags, localsUserID)
				next.Body["updatedAt"] = now
				next.UpdatedAt = now
				g[envParentID] = next
			}
		}
		res.LogTargets = []string{}
		return res, nil
	},
}

func truthy(v any) bool {
	switch n := v.(type) {
	case bool:
		return n
	case float64:
		return n != 0
	case int64:
		return n != 0
	case int:
		return n != 0
	case string:
		return n != ""
	}
	return false
}
