package blocks

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/blob"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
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
		settings, _ := block.Body["settings"].(map[string]any)
		if settings == nil {
			settings = map[string]any{}
		}
		if update, ok := p.Settings.(map[string]any); ok {
			for k, v := range update {
				settings[k] = v
			}
		}
		block.Body["settings"] = settings
		block.Body["updatedAt"] = now
		block.UpdatedAt = now
		g[p.Id] = block
		return res, nil
	},
}

// ConnectBlock handles CONNECT_BLOCK: the appBlock association. The
// encryptedKeysScope set-diff is deferred (see DeleteApp).
var ConnectBlock = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			AppId   string `json:"appId"`
			BlockId string `json:"blockId"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		if g[p.AppId] == nil || bodyStr(g[p.AppId], "type") != "app" ||
			g[p.BlockId] == nil || bodyStr(g[p.BlockId], "type") != "block" {
			return api.Err("Unauthorized", 403)
		}
		if ctx.AppBlocks[p.AppId+"|"+p.BlockId] != nil {
			return api.Err("Unauthorized", 403)
		}
		if !ctx.HasOrgPermission(c.UserID(), "blocks_manage_connections_permitted") ||
			!ctx.EnvParentPermissions(p.AppId, c.UserID())["app_manage_blocks"] {
			return api.Err("Unauthorized", 403)
		}
		for _, env := range ctx.ConnectedBlockEnvironmentsForApp(p.AppId, p.BlockId, "", "") {
			if !ctx.EnvironmentPermissions(bodyStr(env, "id"), c.UserID())["write"] {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			AppId                 string                          `json:"appId"`
			BlockId               string                          `json:"blockId"`
			OrderIndex            any                             `json:"orderIndex"`
			ImportId              string                          `json:"importId"`
			Keys                  *blob.EnvKeys                   `json:"keys"`
			Blobs                 map[string]*blob.EnvParentBlobs `json:"blobs"`
			EncryptedByTrustChain json.RawMessage                 `json:"encryptedByTrustChain"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		id := uid.New()
		body := map[string]any{
			"type": "appBlock", "id": id, "appId": p.AppId, "blockId": p.BlockId,
			"orderIndex": p.OrderIndex, "createdAt": now, "updatedAt": now,
		}
		if p.ImportId != "" {
			body["importId"] = p.ImportId
		}
		graph.Put(g, graphkey.AppBlock(c.OrgID(), p.AppId, p.BlockId, id), body, now)
		res.HandlerContext = map[string]any{"type": "CONNECT_BLOCK", "createdId": id}

		// handler.ts runs getEnvParamsTransactionItems for every graph action
		// that carries keys/blobs; connecting a block re-encrypts the block's
		// envs to every user device and generated envkey.
		if p.Keys != nil || p.Blobs != nil {
			items, err := envParamsItems(c, g, "CONNECT_BLOCK", p.Keys, p.Blobs,
				p.EncryptedByTrustChain, now)
			if err != nil {
				return res, err
			}
			res.Items = db.Merge(res.Items, items)
		}
		res.Items = db.Merge(res.Items, reorderItems(c, g, p.AppId))
		res.Items = db.Merge(res.Items, keyScopeDiff(c, g, now))
		return res, nil
	},
}

// envParamsItems adapts the shared action writer to the api context.
func envParamsItems(c *api.Context, g map[string]*db.Object, action string,
	keys *blob.EnvKeys, blobs map[string]*blob.EnvParentBlobs,
	trustChain json.RawMessage, now int64) (db.ObjectTransactionItems, error) {
	var pubkey json.RawMessage
	switch {
	case c.Auth.OrgUserDevice != nil:
		pubkey, _ = c.Auth.OrgUserDevice.Body["pubkey"].(json.RawMessage)
	case c.Auth.User != nil:
		pubkey, _ = c.Auth.User.Body["pubkey"].(json.RawMessage)
	}
	a := &blob.EnvAuthInfo{OrgID: c.OrgID(), UserID: c.UserID(),
		OrgPermissions: c.Auth.OrgPermissions, Action: action,
		EncryptedByID: c.Auth.EncryptedByID()}
	return blob.ActionEnvParamsItems(a, g, keys, blobs, trustChain, pubkey, false, now)
}

// DeleteBlock handles DELETE_BLOCK: soft-deletes the block and its associations
// and hard-deletes its encrypted keys/blobs.
var DeleteBlock = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "blocks_delete") ||
			g[p.Id] == nil || bodyStr(g[p.Id], "type") != "block" {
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
		ids := []string{p.Id}
		for _, o := range byType["appBlocks"] {
			if bodyStr(o, "blockId") == p.Id {
				ids = append(ids, bodyStr(o, "id"))
			}
		}
		for _, o := range byType["groupMemberships"] {
			if bodyStr(o, "objectId") == p.Id {
				ids = append(ids, bodyStr(o, "id"))
			}
		}
		for _, o := range byType["appGroupBlocks"] {
			if bodyStr(o, "blockId") == p.Id {
				ids = append(ids, bodyStr(o, "id"))
			}
		}
		for _, o := range byType["environments"] {
			if bodyStr(o, "envParentId") == p.Id {
				ids = append(ids, bodyStr(o, "id"))
			}
		}
		graph.DeleteGraphObjects(g, ids, now)
		if c.Prev != nil {
			for _, geID := range updatedGeneratedEnvkeysForBlock(c.Prev, g, p.Id) {
				next := graph.Replace(g, geID)
				next.Body["blobsUpdatedAt"] = now
				next.Body["updatedAt"] = now
				next.UpdatedAt = now
				g[geID] = next
			}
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

// DisconnectBlock handles DISCONNECT_BLOCK: removes one appBlock association.
var DisconnectBlock = graphaction.Handler{
	ClearOrphanedLocals: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		appBlock := g[p.Id]
		if appBlock == nil || bodyStr(appBlock, "type") != "appBlock" {
			return api.Err("Unauthorized", 403)
		}
		appID := bodyStr(appBlock, "appId")
		ctx := graph.NewCtx(g)
		if !ctx.HasOrgPermission(c.UserID(), "blocks_manage_connections_permitted") ||
			!ctx.EnvParentPermissions(appID, c.UserID())["app_manage_blocks"] {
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
		appBlock := g[p.Id]
		appID, blockID := bodyStr(appBlock, "appId"), bodyStr(appBlock, "blockId")
		graph.DeleteGraphObjects(g, []string{p.Id}, now)

		// handler.ts's encryptedKeysScope set-diff: dropping a connection removes
		// the block's keyable-parent rows for the app's generated envkeys and any
		// user-device rows the block made visible.
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if bodyStr(ge, "appId") != appID || ge.DeletedAt != nil {
				continue
			}
			res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
				db.Scope{Pkey: "envkey|" + bodyStr(ge, "envkeyIdPart"), Scope: blockID})
		}
		res.Items = db.Merge(res.Items, keyScopeDiff(c, g, now))
		return res, nil
	},
}

// ReorderBlocks handles REORDER_BLOCKS: sets appBlock orderIndex for every
// connected block and stamps the app's generated envkeys so clients refetch.
var ReorderBlocks = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			AppId string         `json:"appId"`
			Order map[string]any `json:"order"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ctx := graph.NewCtx(g)
		if g[p.AppId] == nil || bodyStr(g[p.AppId], "type") != "app" ||
			!ctx.HasOrgPermission(c.UserID(), "blocks_manage_connections_permitted") ||
			!ctx.EnvParentPermissions(p.AppId, c.UserID())["app_manage_blocks"] {
			return api.Err("Unauthorized", 403)
		}
		blockIDs := map[string]bool{}
		for _, ab := range graph.GraphTypes(g)["appBlocks"] {
			if bodyStr(ab, "appId") == p.AppId {
				blockIDs[bodyStr(ab, "blockId")] = true
			}
		}
		if len(blockIDs) < 2 || len(p.Order) != len(blockIDs) {
			return api.Err("Unauthorized", 403)
		}
		for id := range p.Order {
			if !blockIDs[id] {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			AppId string         `json:"appId"`
			Order map[string]any `json:"order"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		for _, ab := range graph.GraphTypes(g)["appBlocks"] {
			if bodyStr(ab, "appId") != p.AppId {
				continue
			}
			blockID := bodyStr(ab, "blockId")
			order, ok := p.Order[blockID]
			if !ok {
				continue
			}
			next := graph.Replace(g, bodyStr(ab, "id"))
			next.Body["orderIndex"] = order
			if n, ok := toInt64(order); ok {
				next.OrderIndex = &n
			}
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(ab, "id")] = next
		}
		// handler.ts returns every active generated envkey of the app as
		// updatedGeneratedEnvkeyIds; the handler stamps blobsUpdatedAt on them.
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if bodyStr(ge, "appId") != p.AppId || ge.DeletedAt != nil {
				continue
			}
			next := graph.Replace(g, bodyStr(ge, "id"))
			next.Body["blobsUpdatedAt"] = now
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(ge, "id")] = next
		}
		res.Items = db.Merge(res.Items, reorderItems(c, g, p.AppId))
		return res, nil
	},
}

// reorderItems mirrors getReorderEncryptedKeysTransactionItems: when a block's
// appBlock orderIndex changed, stamp orderIndex on that block's generated-envkey
// key/blob scopes so envkey fetch responses merge blocks in the new order.
func reorderItems(c *api.Context, g map[string]*db.Object, appID string) db.ObjectTransactionItems {
	var items db.ObjectTransactionItems
	if c.Prev == nil {
		return items
	}
	oldOrder := map[string]float64{}
	for _, ab := range graph.GraphTypes(c.Prev)["appBlocks"] {
		if bodyStr(ab, "appId") == appID {
			oldOrder[bodyStr(ab, "blockId")] = orderIndexOf(ab)
		}
	}
	changed := map[string]float64{}
	for _, ab := range graph.GraphTypes(g)["appBlocks"] {
		if bodyStr(ab, "appId") != appID {
			continue
		}
		blockID := bodyStr(ab, "blockId")
		updated := orderIndexOf(ab)
		if was, ok := oldOrder[blockID]; ok && was == updated {
			continue
		}
		changed[blockID] = updated
	}
	if len(changed) == 0 {
		return items
	}
	for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
		if bodyStr(ge, "appId") != appID || ge.DeletedAt != nil {
			continue
		}
		envkeyIDPart := bodyStr(ge, "envkeyIdPart")
		for blockID, order := range changed {
			items.OrderUpdateScopes = append(items.OrderUpdateScopes, db.OrderUpdateScope{
				Pkey: "envkey|" + envkeyIDPart, Scope: blockID, OrderIndex: int64(order),
			})
		}
	}
	return items
}

func orderIndexOf(o *db.Object) float64 {
	if v, ok := o.Body["orderIndex"]; ok {
		return toFloat(v)
	}
	if o.OrderIndex != nil {
		return float64(*o.OrderIndex)
	}
	return 0
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	}
	return 0, false
}

// updatedGeneratedEnvkeysForBlock mirrors getUpdatedGeneratedEnvkeyIds: active
// generated envkeys that pull keys from the block's environments (or the
// connected app environments they mirror) are marked blobsUpdatedAt.
func updatedGeneratedEnvkeysForBlock(prev, g map[string]*db.Object, blockID string) []string {
	ctx := graph.NewCtx(prev)
	block := prev[blockID]
	if block == nil {
		return nil
	}
	blockLocals, _ := block.Body["localsUpdatedAtByUserId"].(map[string]any)
	connectedEnvs := map[string]bool{}
	for _, env := range graph.GraphTypes(prev)["environments"] {
		if bodyStr(env, "envParentId") != blockID {
			continue
		}
		role := prev[bodyStr(env, "environmentRoleId")]
		hasLocals := bodyBool(role, "hasLocalKeys") && len(blockLocals) > 0
		if toFloat(env.Body["envUpdatedAt"]) == 0 && !hasLocals {
			continue
		}
		connectedEnvs[bodyStr(env, "id")] = true
		for _, ab := range graph.GraphTypes(prev)["appBlocks"] {
			if bodyStr(ab, "blockId") != blockID {
				continue
			}
			for _, ae := range ctx.ConnectedBlockEnvironmentsForApp(
				bodyStr(ab, "appId"), blockID, "", bodyStr(env, "environmentRoleId")) {
				connectedEnvs[bodyStr(ae, "id")] = true
			}
		}
	}
	parents := map[string]bool{}
	for _, t := range []string{"servers", "localKeys"} {
		for _, kp := range graph.GraphTypes(prev)[t] {
			if connectedEnvs[bodyStr(kp, "environmentId")] {
				parents[bodyStr(kp, "id")] = true
			}
		}
	}
	var out []string
	for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
		if ge.DeletedAt != nil || !parents[bodyStr(ge, "keyableParentId")] {
			continue
		}
		out = append(out, bodyStr(ge, "id"))
	}
	return out
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	}
	return 0
}

// keyScopeDiff is handler.ts's getCurrentEncryptedKeys set-diff for the
// connect/disconnect scope: delete user-device key rows the block no longer
// makes visible. ponytail: computes every user's key set for the org; scope it
// to the app's users if connect/disconnect ever shows up in a profile.
func keyScopeDiff(c *api.Context, g map[string]*db.Object, now int64) db.ObjectTransactionItems {
	if c.Prev == nil {
		return db.ObjectTransactionItems{}
	}
	ids := map[string]bool{}
	for _, list := range [][]*db.Object{graph.GraphTypes(c.Prev)["orgUsers"],
		graph.GraphTypes(c.Prev)["cliUsers"], graph.GraphTypes(g)["orgUsers"],
		graph.GraphTypes(g)["cliUsers"]} {
		for _, u := range list {
			ids[bodyStr(u, "id")] = true
		}
	}
	userIDs := make([]string, 0, len(ids))
	for id := range ids {
		userIDs = append(userIDs, id)
	}
	before := blob.CurrentKeys(c.Prev, c.OrgID(), userIDs, now)
	after := blob.CurrentKeys(g, c.OrgID(), userIDs, now)
	return blob.DiffKeys(c.OrgID(), before, after)
}
