package envs

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/graphaction"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

// DeleteEnvironment handles DELETE_ENVIRONMENT.
var DeleteEnvironment = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanDeleteEnvironment(c.UserID(), p.Id) {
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
		env := g[p.Id]
		if env == nil {
			return res, api.Err("Unauthorized", 403)
		}
		envParentID := bodyStrOf(env, "envParentId")
		envParent := g[envParentID]
		ctx := graph.NewCtx(g)
		if bodyStrOf(envParent, "type") == "app" {
			for _, ge := range ctx.ConnectedActiveGeneratedEnvkeys(p.Id) {
				res.ClearEnvkeySockets = append(res.ClearEnvkeySockets, api.EnvkeySocketClear{
					OrgID: c.OrgID(), GeneratedEnvkeyID: bodyStrOf(ge, "id"),
				})
			}
		} else {
			seen := map[string]bool{}
			for _, ge := range ctx.ConnectedActiveGeneratedEnvkeys(p.Id) {
				blockEnvs := ctx.ConnectedBlockEnvironmentsForApp(
					bodyStrOf(ge, "appId"), bodyStrOf(ge, "environmentId"), "", "")
				updated := false
				for _, be := range blockEnvs {
					if bodyNum(be, "envUpdatedAt") != 0 {
						updated = true
						break
					}
				}
				if updated {
					id := bodyStrOf(ge, "id")
					if !seen[id] {
						seen[id] = true
						res.UpdatedGeneratedEnvkeyIDs = append(res.UpdatedGeneratedEnvkeyIDs, id)
					}
				}
			}
		}
		res.LogTargets = envLogTargets(g, p.Id)
		orgID := c.OrgID()
		res.Items.HardDeleteScopes = []db.Scope{
			{Pkey: "encryptedBlobs|" + orgID, Scope: "env|" + envParentID + "|" + p.Id},
			{Pkey: "encryptedBlobs|" + orgID, Scope: "changeset|" + envParentID + "|" + p.Id},
			{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true, Scope: "env|" + envParentID + "|" + p.Id},
			{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true, Scope: "changeset|" + envParentID + "|" + p.Id},
		}
		graph.DeleteEnvironmentGraph(g, p.Id, now)
		return res, nil
	},
}

// UpdateEnvironmentSettings handles UPDATE_ENVIRONMENT_SETTINGS for a base
// environment.
var UpdateEnvironmentSettings = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanUpdateEnvironmentSettings(c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id       string `json:"id"`
			Settings any    `json:"settings"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil {
			return res, api.Err("Unauthorized", 403)
		}
		env := graph.Replace(g, p.Id)
		env.Body["settings"] = p.Settings
		env.Body["updatedAt"] = now
		env.UpdatedAt = now
		g[p.Id] = env
		res.LogTargets = envLogTargets(g, p.Id)
		return res, nil
	},
}

// CreateVariableGroup handles CREATE_VARIABLE_GROUP.
var CreateVariableGroup = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			EnvParentId      string `json:"envParentId"`
			SubEnvironmentId string `json:"subEnvironmentId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanCreateOrDeleteVariableGroup(c.UserID(), p.EnvParentId, p.SubEnvironmentId) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			EnvParentId      string `json:"envParentId"`
			SubEnvironmentId string `json:"subEnvironmentId"`
			Name             string `json:"name"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		id := uid.New()
		body := map[string]any{
			"type": "variableGroup", "id": id,
			"envParentId": p.EnvParentId, "name": p.Name,
			"createdAt": now, "updatedAt": now,
		}
		if p.SubEnvironmentId != "" {
			body["subEnvironmentId"] = p.SubEnvironmentId
		}
		graph.Put(g, graphkey.VariableGroup(c.OrgID(), p.EnvParentId, id), body, now)
		res.LogTargets = []string{}
		return res, nil
	},
}

// DeleteVariableGroup handles DELETE_VARIABLE_GROUP.
var DeleteVariableGroup = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		vg := g[p.Id]
		if vg == nil || bodyStrOf(vg, "type") != "variableGroup" {
			return api.Err("Unauthorized", 403)
		}
		if !graph.NewCtx(g).CanCreateOrDeleteVariableGroup(c.UserID(),
			bodyStrOf(vg, "envParentId"), bodyStrOf(vg, "subEnvironmentId")) {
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
		graph.DeleteGraphObjects(g, []string{p.Id}, now)
		res.LogTargets = []string{}
		return res, nil
	},
}
