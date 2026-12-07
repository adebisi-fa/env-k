// Package orgs ports the org-level graph actions.
package orgs

import (
	"encoding/json"
	"net"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

// RenameOrg handles RENAME_ORG (org_rename).
var RenameOrg = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_rename") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		org := graph.Replace(g, c.OrgID())
		org.Body["name"] = p.Name
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}

// UpdateOrgSettings handles UPDATE_ORG_SETTINGS (org_manage_settings).
var UpdateOrgSettings = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_settings") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var settings map[string]any
		if err := json.Unmarshal(payload, &settings); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		org := graph.Replace(g, c.OrgID())
		org.Body["settings"] = settings
		if isImport, _ := settings["isImport"].(bool); isImport {
			org.Body["orgSettingsImported"] = true
		}
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org
		return res, nil
	},
}

// SetOrgAllowedIPs handles SET_ORG_ALLOWED_IPS (org_manage_firewall): validates
// the IP lists, refuses to lock the caller out, and re-derives every generated
// envkey's allowed IPs.
var SetOrgAllowedIPs = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !graph.NewCtx(g).HasOrgPermission(c.UserID(), "org_manage_firewall") {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			EnvironmentRoleIpsAllowed map[string]any `json:"environmentRoleIpsAllowed"`
			LocalIpsAllowed           []string       `json:"localIpsAllowed"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if p.EnvironmentRoleIpsAllowed == nil {
			return res, api.Err("missing environmentRoleIpsAllowed", 422)
		}
		if p.LocalIpsAllowed != nil {
			for _, ip := range p.LocalIpsAllowed {
				if !isValidIPOrCIDR(ip) {
					return res, api.Err("Invalid IP or CIDR address", 422)
				}
			}
			if !auth.IPMatchesAny(c.RequestIP, p.LocalIpsAllowed) {
				return res, api.Err("Current user IP not allowed by localIpsAllowed", 422)
			}
		}
		for _, ipsAny := range p.EnvironmentRoleIpsAllowed {
			ips, _ := ipsAny.([]any)
			for _, ipAny := range ips {
				if s, ok := ipAny.(string); ok && !isValidIPOrCIDR(s) {
					return res, api.Err("Invalid IP or CIDR address", 422)
				}
			}
		}

		org := graph.Replace(g, c.OrgID())
		org.Body["localIpsAllowed"] = p.LocalIpsAllowed
		org.Body["environmentRoleIpsAllowed"] = p.EnvironmentRoleIpsAllowed
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[c.OrgID()] = org

		ctx := graph.NewCtx(g)
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			env := g[bodyStr(ge, "environmentId")]
			if env == nil {
				continue
			}
			next := graph.Replace(g, bodyStr(ge, "id"))
			if allowed := ctx.AppAllowedIPs(bodyStr(ge, "appId"), bodyStr(env, "environmentRoleId")); allowed != nil {
				next.Body["allowedIps"] = allowed
			} else {
				delete(next.Body, "allowedIps")
			}
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			g[bodyStr(ge, "id")] = next
		}
		return res, nil
	},
}

func isValidIPOrCIDR(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

func bodyStr(o *db.Object, k string) string {
	if o == nil {
		return ""
	}
	s, _ := o.Body[k].(string)
	return s
}

// RenameUser handles RENAME_USER (canManageOrgUser on the target).
var RenameUser = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !graph.NewCtx(g).CanManageOrgUser(c.UserID(), p.Id) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id        string `json:"id"`
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		user := graph.Replace(g, p.Id)
		user.Body["firstName"] = p.FirstName
		user.Body["lastName"] = p.LastName
		user.Body["updatedAt"] = now
		user.UpdatedAt = now
		g[p.Id] = user
		return res, nil
	},
}

// DeleteOrg handles DELETE_ORG: erases every org row and its key material.
var DeleteOrg = graphaction.Handler{
	Authorize: func(c *api.Context, _ json.RawMessage, g map[string]*db.Object) error {
		if !c.Auth.OrgPermissions["org_delete"] {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		orgID := c.OrgID()
		for _, o := range g {
			if o.Pkey == "billing" {
				continue
			}
			res.Items.SoftDeleteKeys = append(res.Items.SoftDeleteKeys,
				db.DbKey{Pkey: o.Pkey, Skey: o.Skey})
		}
		// the whole org's key material goes with it (the TS set-diff reduces to
		// this for a full delete)
		res.Items.HardDeleteScopes = append(res.Items.HardDeleteScopes,
			db.Scope{Pkey: "encryptedKeys|" + orgID, PkeyPrefix: true},
			db.Scope{Pkey: "encryptedBlobs|" + orgID, PkeyPrefix: true},
			db.Scope{Pkey: "envkey|", PkeyPrefix: true})
		return res, nil
	},
}

// RemoveUser handles REMOVE_USER: removes or deactivates a user (self-removal or
// org_manage_users over the target's role).
var RemoveUser = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if !canRemoveFromOrg(graph.NewCtx(g), c.UserID(), p.Id) {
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
		graph.NewCtx(g).DeleteUserGraph(p.Id, now)
		res.Items = db.Merge(res.Items, graph.DeleteUsersItems(c.OrgID(), []string{p.Id}))
		return res, nil
	},
}

// canRemoveFromOrg mirrors authz.canRemoveFromOrg.
func canRemoveFromOrg(ctx *graph.Ctx, currentUserID, targetUserID string) bool {
	if !ctx.CanManageOrgUser(currentUserID, targetUserID) &&
		!(currentUserID == targetUserID && ctx.CanAuthorize(currentUserID)) {
		return false
	}
	target := ctx.G[targetUserID]
	if target == nil {
		return false
	}
	role := ctx.G[bodyStr(target, "orgRoleId")]
	if role == nil {
		return false
	}
	if isDefault, _ := role.Body["isDefault"].(bool); isDefault &&
		bodyStr(role, "defaultName") == "Org Owner" &&
		(graph.BodyBool(target, "isCreator") || graph.Nonzero(target.Body["inviteAcceptedAt"])) {
		owners := 0
		for _, u := range graph.GraphTypes(ctx.G)["orgUsers"] {
			if bodyStr(u, "orgRoleId") == bodyStr(role, "id") {
				owners++
			}
		}
		if owners == 1 {
			return false
		}
	}
	return true
}
