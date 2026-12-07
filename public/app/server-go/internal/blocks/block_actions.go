package blocks

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// RenameBlock handles RENAME_BLOCK: blocks_rename, or app_rename on every
// connected app.
var RenameBlock = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "block" {
			return api.Err("Unauthorized", 403)
		}
		ctx := graph.NewCtx(g)
		if !ctx.HasOrgPermission(c.UserID(), "blocks_rename") &&
			!ctx.ConnectedAppPermissionsIntersectionForBlock(p.Id, c.UserID())["app_rename"] {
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
		block := graph.Replace(g, p.Id)
		block.Body["name"] = p.Name
		block.Body["updatedAt"] = now
		block.UpdatedAt = now
		g[p.Id] = block
		return res, nil
	},
}

// UpdateBlockSettings handles UPDATE_BLOCK_SETTINGS (blocks_manage_settings).
var UpdateBlockSettings = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "block" ||
			!graph.NewCtx(g).HasOrgPermission(c.UserID(), "blocks_manage_settings") {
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
		block := graph.Replace(g, p.Id)
		block.Body["settings"] = p.Settings
		block.Body["updatedAt"] = now
		block.UpdatedAt = now
		g[p.Id] = block
		return res, nil
	},
}
