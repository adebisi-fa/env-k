package envs

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// CreateEnvironment handles CREATE_ENVIRONMENT: a base environment (one per
// role per env parent) or a sub-environment (branch) under a base one.
var CreateEnvironment = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			EnvParentId         string `json:"envParentId"`
			EnvironmentRoleId   string `json:"environmentRoleId"`
			IsSub               bool   `json:"isSub"`
			ParentEnvironmentId string `json:"parentEnvironmentId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		if p.IsSub {
			parent := g[p.ParentEnvironmentId]
			if parent == nil || bodyStrOf(parent, "type") != "environment" ||
				bodyBoolOf(parent, "isSub") ||
				!ctx.EnvironmentPermissions(p.ParentEnvironmentId, c.UserID())["write_branches"] {
				return api.Err("Unauthorized", 403)
			}
			return nil
		}
		// canCreateOrDeleteBaseEnvironments: block -> org perm, app -> app perm
		envParent := g[p.EnvParentId]
		if envParent == nil {
			return api.Err("Unauthorized", 403)
		}
		switch bodyStrOf(envParent, "type") {
		case "block":
			if !ctx.HasOrgPermission(c.UserID(), "blocks_manage_environments") {
				return api.Err("Unauthorized", 403)
			}
		case "app":
			if !ctx.EnvParentPermissions(p.EnvParentId, c.UserID())["app_manage_environments"] {
				return api.Err("Unauthorized", 403)
			}
		default:
			return api.Err("Unauthorized", 403)
		}
		// one environment per role per env parent
		for _, e := range graph.GraphTypes(g)["environments"] {
			if bodyStrOf(e, "envParentId") == p.EnvParentId &&
				bodyStrOf(e, "environmentRoleId") == p.EnvironmentRoleId {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		id := uid.New()
		body := map[string]any{
			"type": "environment", "id": id,
			"createdAt":            now,
			"updatedAt":            now,
			"upgradedCrypto-2.1.0": true,
		}
		for _, k := range []string{"envParentId", "environmentRoleId", "isSub",
			"parentEnvironmentId", "subName", "importId"} {
			if v, ok := p[k]; ok {
				body[k] = v
			}
		}
		envParentID, _ := p["envParentId"].(string)
		graph.Put(g, graphkey.Environment(c.OrgID(), envParentID, id), body, now)
		res.LogTargets = envLogTargets(g, id)
		return res, nil
	},
}

// envLogTargets is the logTargetIds envs.ts/keyable_parents.ts attach to
// environment and key actions: env parent, environment role, sub-env composite,
// plus any extra ids (created object, keyable parent, "locals").
func envLogTargets(g map[string]*db.Object, environmentID string, extra ...string) []string {
	out := append([]string{}, extra...)
	env := g[environmentID]
	if env == nil {
		return out
	}
	out = append(out, bodyStrOf(env, "envParentId"), bodyStrOf(env, "environmentRoleId"))
	if bodyBoolOf(env, "isSub") {
		out = append(out, graph.EnvironmentCompositeID(env))
	}
	return out
}

func bodyStrOf(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func bodyBoolOf(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}
