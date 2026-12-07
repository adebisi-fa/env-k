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

// CreateServer handles CREATE_SERVER: the server (envkey host) object. The
// envkey material itself arrives separately via GENERATE_KEY (generated-envkey
// cluster). canCreateServer: env role allows servers, caller can read the env
// and manage the app's servers.
var CreateServer = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			EnvironmentId string `json:"environmentId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		env := g[p.EnvironmentId]
		if env == nil || bodyStrOf(env, "type") != "environment" {
			return api.Err("Unauthorized", 403)
		}
		app := g[bodyStrOf(env, "envParentId")]
		if app == nil || bodyStrOf(app, "type") != "app" {
			return api.Err("Unauthorized", 403)
		}
		role := g[bodyStrOf(env, "environmentRoleId")]
		if role == nil || !bodyBoolOf(role, "hasServers") {
			return api.Err("Unauthorized", 403)
		}
		if !ctx.EnvironmentPermissions(p.EnvironmentId, c.UserID())["read"] ||
			!ctx.EnvParentPermissions(bodyStrOf(app, "id"), c.UserID())["app_manage_servers"] {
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
		id := uid.New()
		body := map[string]any{"type": "server", "id": id, "createdAt": now, "updatedAt": now}
		for _, k := range []string{"appId", "environmentId", "name", "importId"} {
			if v, ok := p[k]; ok {
				body[k] = v
			}
		}
		appID, _ := p["appId"].(string)
		graph.Put(g, graphkey.Server(c.OrgID(), appID, id), body, now)
		return res, nil
	},
}
