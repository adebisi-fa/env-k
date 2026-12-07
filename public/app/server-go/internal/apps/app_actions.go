package apps

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// RenameApp handles RENAME_APP (app_rename).
var RenameApp = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil || !graph.NewCtx(g).EnvParentPermissions(p.Id, c.UserID())["app_rename"] {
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
		app := graph.Replace(g, p.Id)
		app.Body["name"] = p.Name
		app.Body["updatedAt"] = now
		app.UpdatedAt = now
		g[p.Id] = app
		return res, nil
	},
}

// UpdateAppSettings handles UPDATE_APP_SETTINGS (app_manage_settings).
var UpdateAppSettings = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil || !graph.NewCtx(g).EnvParentPermissions(p.Id, c.UserID())["app_manage_settings"] {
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
		app := graph.Replace(g, p.Id)
		app.Body["settings"] = p.Settings
		app.Body["updatedAt"] = now
		app.UpdatedAt = now
		g[p.Id] = app
		return res, nil
	},
}
