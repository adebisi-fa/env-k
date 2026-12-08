// Package rbacactions ports the environment-role RBAC actions
// (api_handlers/rbac.ts). App/org roles are seeded defaults only in this fork;
// the import/export archive flow exercises these five actions.
package rbacactions

import (
	"encoding/json"
	"sort"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

func bodyBool(o *db.Object, k string) bool {
	if o == nil {
		return false
	}
	b, _ := o.Body[k].(bool)
	return b
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CreateEnvironmentRole handles RBAC_CREATE_ENVIRONMENT_ROLE.
var CreateEnvironmentRole = graphaction.Handler{
	RbacUpdate: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			AppRoleEnvironmentRoles map[string]any `json:"appRoleEnvironmentRoles"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		var appRoleIDs []string
		for _, role := range graph.GraphTypes(g)["appRoles"] {
			if !bodyBool(role, "hasFullEnvironmentPermissions") {
				appRoleIDs = append(appRoleIDs, bodyStr(role, "id"))
			}
		}
		sort.Strings(appRoleIDs)
		if !equalStrings(appRoleIDs, sortedKeys(p.AppRoleEnvironmentRoles)) {
			return api.Err("Unauthorized", 403)
		}
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_environment_roles") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Name                    string         `json:"name"`
			Description             string         `json:"description"`
			HasLocalKeys            *bool          `json:"hasLocalKeys"`
			HasServers              *bool          `json:"hasServers"`
			DefaultAllApps          bool           `json:"defaultAllApps"`
			DefaultAllBlocks        bool           `json:"defaultAllBlocks"`
			Settings                map[string]any `json:"settings"`
			ImportId                string         `json:"importId"`
			AppRoleEnvironmentRoles map[string]any `json:"appRoleEnvironmentRoles"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		roles := graph.GraphTypes(g)["environmentRoles"]
		var order float64
		for _, role := range roles {
			var v float64
			switch n := role.Body["orderIndex"].(type) {
			case float64:
				v = n
			case int64:
				v = float64(n)
			}
			if v > order {
				order = v
			}
		}
		if len(roles) > 0 {
			order++
		}
		id := uid.New()
		roleBody := map[string]any{
			"type": "environmentRole", "id": id, "isDefault": false,
			"orderIndex": order, "createdAt": now, "updatedAt": now,
		}
		if p.Name != "" {
			roleBody["name"] = p.Name
		}
		if p.Description != "" {
			roleBody["description"] = p.Description
		}
		if p.HasLocalKeys != nil {
			roleBody["hasLocalKeys"] = *p.HasLocalKeys
		}
		if p.HasServers != nil {
			roleBody["hasServers"] = *p.HasServers
		}
		if p.DefaultAllApps {
			roleBody["defaultAllApps"] = true
		}
		if p.DefaultAllBlocks {
			roleBody["defaultAllBlocks"] = true
		}
		if p.Settings != nil {
			roleBody["settings"] = p.Settings
		}
		if p.ImportId != "" {
			roleBody["importId"] = p.ImportId
		}
		graph.Put(g, graphkey.EnvironmentRole(c.OrgID(), id), roleBody, now)

		addEnv := func(envParentID string) {
			envID := uid.New()
			graph.Put(g, graphkey.Environment(c.OrgID(), envParentID, envID), map[string]any{
				"type": "environment", "id": envID, "envParentId": envParentID,
				"environmentRoleId": id, "isSub": false, "settings": map[string]any{},
				"upgradedCrypto-2.1.0": true, "createdAt": now, "updatedAt": now,
			}, now)
		}
		if p.DefaultAllApps {
			for _, app := range graph.GraphTypes(g)["apps"] {
				addEnv(bodyStr(app, "id"))
			}
		}
		if p.DefaultAllBlocks {
			for _, block := range graph.GraphTypes(g)["blocks"] {
				addEnv(bodyStr(block, "id"))
			}
		}
		for appRoleID, perms := range p.AppRoleEnvironmentRoles {
			arerID := uid.New()
			graph.Put(g, graphkey.AppRoleEnvironmentRole(c.OrgID(), arerID), map[string]any{
				"type": "appRoleEnvironmentRole", "id": arerID, "appRoleId": appRoleID,
				"environmentRoleId": id, "permissions": perms,
				"createdAt": now, "updatedAt": now,
			}, now)
		}
		targets := []string{id}
		if p.DefaultAllApps {
			for _, app := range graph.GraphTypes(g)["apps"] {
				targets = append(targets, bodyStr(app, "id"))
			}
		}
		if p.DefaultAllBlocks {
			for _, block := range graph.GraphTypes(g)["blocks"] {
				targets = append(targets, bodyStr(block, "id"))
			}
		}
		res.LogTargets = targets
		return res, nil
	},
}

// DeleteEnvironmentRole handles RBAC_DELETE_ENVIRONMENT_ROLE.
var DeleteEnvironmentRole = graphaction.Handler{
	RbacUpdate: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		role := g[p.Id]
		if role == nil || bodyStr(role, "type") != "environmentRole" ||
			bodyBool(role, "isDefault") ||
			!graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_environment_roles") {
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
		orgID := c.OrgID()
		byType := graph.GraphTypes(g)
		var envs []*db.Object
		for _, env := range byType["environments"] {
			if bodyStr(env, "environmentRoleId") == p.Id {
				envs = append(envs, env)
			}
		}
		envIDs := map[string]bool{}
		for _, env := range envs {
			envIDs[bodyStr(env, "id")] = true
		}
		var keyableIDs []string
		keyableSet := map[string]bool{}
		for _, group := range [][]*db.Object{byType["servers"], byType["localKeys"]} {
			for _, kp := range group {
				if envIDs[bodyStr(kp, "environmentId")] {
					keyableIDs = append(keyableIDs, bodyStr(kp, "id"))
					keyableSet[bodyStr(kp, "id")] = true
				}
			}
		}
		deleteIDs := []string{p.Id}
		for _, env := range envs {
			deleteIDs = append(deleteIDs, bodyStr(env, "id"))
		}
		for _, arer := range byType["appRoleEnvironmentRoles"] {
			if bodyStr(arer, "environmentRoleId") == p.Id {
				deleteIDs = append(deleteIDs, bodyStr(arer, "id"))
			}
		}
		deleteIDs = append(deleteIDs, keyableIDs...)
		var envkeyParts []string
		for _, ge := range byType["generatedEnvkeys"] {
			if keyableSet[bodyStr(ge, "keyableParentId")] {
				deleteIDs = append(deleteIDs, bodyStr(ge, "id"))
				envkeyParts = append(envkeyParts, bodyStr(ge, "envkeyIdPart"))
			}
		}
		clearFirewall := func(o *db.Object) {
			allowed, _ := o.Body["environmentRoleIpsAllowed"].(map[string]any)
			if _, ok := allowed[p.Id]; !ok {
				return
			}
			next := graph.Replace(g, bodyStr(o, "id"))
			delete(allowed, p.Id)
			next.Body["environmentRoleIpsAllowed"] = allowed
			next.UpdatedAt = now
			g[bodyStr(o, "id")] = next
		}
		if org := g[orgID]; org != nil {
			clearFirewall(org)
		}
		for _, app := range byType["apps"] {
			clearFirewall(app)
		}
		graph.DeleteGraphObjects(g, deleteIDs, now)

		for _, env := range envs {
			parent, envID := bodyStr(env, "envParentId"), bodyStr(env, "id")
			for _, scope := range []string{"env|" + parent + "|" + envID, "changeset|" + parent + "|" + envID} {
				res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
					db.Scope{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true, Scope: scope},
					db.Scope{Pkey: "encryptedBlobs|" + orgID, PkeyPrefix: true, Scope: scope})
			}
		}
		for _, part := range envkeyParts {
			if part != "" {
				res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
					db.Scope{Pkey: "envkey|" + part})
			}
		}
		targets := []string{p.Id}
		for _, env := range envs {
			targets = append(targets, bodyStr(env, "envParentId"))
		}
		res.LogTargets = dedupe(targets)
		return res, nil
	},
}

// UpdateEnvironmentRole handles RBAC_UPDATE_ENVIRONMENT_ROLE.
var UpdateEnvironmentRole = graphaction.Handler{
	ClearOrphanedLocals: true,
	RbacUpdate:          true,
	Authorize:           authorizeManageRole,
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p map[string]any
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		id, _ := p["id"].(string)
		role := graph.Replace(g, id)
		isDefault := bodyBool(role, "isDefault")
		for _, k := range []string{"name", "description", "hasLocalKeys",
			"hasServers", "defaultAllApps", "defaultAllBlocks", "settings"} {
			if v, ok := p[k]; ok {
				role.Body[k] = v
			}
		}
		role.Body["updatedAt"] = now
		role.UpdatedAt = now
		g[id] = role

		addEnv := func(envParentID string) {
			for _, env := range graph.GraphTypes(g)["environments"] {
				if bodyStr(env, "envParentId") == envParentID &&
					bodyStr(env, "environmentRoleId") == id {
					return
				}
			}
			envID := uid.New()
			graph.Put(g, graphkey.Environment(c.OrgID(), envParentID, envID), map[string]any{
				"type": "environment", "id": envID, "envParentId": envParentID,
				"environmentRoleId": id, "isSub": false, "settings": map[string]any{},
				"envUpdatedAt": now, "createdAt": now, "updatedAt": now,
			}, now)
		}
		if !isDefault {
			if b, _ := p["defaultAllApps"].(bool); b {
				for _, app := range graph.GraphTypes(g)["apps"] {
					addEnv(bodyStr(app, "id"))
				}
			}
			if b, _ := p["defaultAllBlocks"].(bool); b {
				for _, block := range graph.GraphTypes(g)["blocks"] {
					addEnv(bodyStr(block, "id"))
				}
			}
		}
		res.LogTargets = roleTargets(g, id)
		return res, nil
	},
}

// UpdateEnvironmentRoleSettings handles RBAC_UPDATE_ENVIRONMENT_ROLE_SETTINGS.
var UpdateEnvironmentRoleSettings = graphaction.Handler{
	Authorize: authorizeManageRole,
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id       string         `json:"id"`
			Settings map[string]any `json:"settings"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		role := graph.Replace(g, p.Id)
		role.Body["settings"] = p.Settings
		role.Body["updatedAt"] = now
		role.UpdatedAt = now
		g[p.Id] = role
		res.LogTargets = roleTargets(g, p.Id)
		return res, nil
	},
}

// ReorderEnvironmentRoles handles RBAC_REORDER_ENVIRONMENT_ROLES.
var ReorderEnvironmentRoles = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_environment_roles") {
			return api.Err("Unauthorized", 403)
		}
		var order map[string]any
		if err := json.Unmarshal(payload, &order); err != nil {
			return api.Err("invalid payload", 400)
		}
		for _, role := range graph.GraphTypes(g)["environmentRoles"] {
			if _, ok := order[bodyStr(role, "id")].(float64); !ok {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var order map[string]float64
		if err := json.Unmarshal(payload, &order); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		for id, index := range order {
			if g[id] == nil {
				continue
			}
			next := graph.Replace(g, id)
			next.Body["orderIndex"] = index
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[id] = next
		}
		targets := map[string]bool{}
		for _, env := range graph.GraphTypes(g)["environments"] {
			targets[bodyStr(env, "envParentId")] = true
		}
		for id := range targets {
			res.LogTargets = append(res.LogTargets, id)
		}
		return res, nil
	},
}

func authorizeManageRole(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
	var p struct {
		Id string `json:"id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return api.Err("invalid payload", 400)
	}
	role := g[p.Id]
	if role == nil || bodyStr(role, "type") != "environmentRole" ||
		!graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_environment_roles") {
		return api.Err("Unauthorized", 403)
	}
	return nil
}

func roleTargets(g map[string]*db.Object, roleID string) []string {
	targets := map[string]bool{roleID: true}
	for _, env := range graph.GraphTypes(g)["environments"] {
		if bodyStr(env, "environmentRoleId") == roleID {
			targets[bodyStr(env, "envParentId")] = true
		}
	}
	out := make([]string, 0, len(targets))
	for id := range targets {
		out = append(out, id)
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
