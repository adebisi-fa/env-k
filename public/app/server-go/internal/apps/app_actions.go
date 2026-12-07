package apps

import (
	"encoding/json"
	"net"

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
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "app" ||
			!graph.NewCtx(g).EnvParentPermissions(p.Id, c.UserID())["app_rename"] {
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
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "app" ||
			!graph.NewCtx(g).EnvParentPermissions(p.Id, c.UserID())["app_manage_settings"] {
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

// SetAppAllowedIPs handles SET_APP_ALLOWED_IPS (app_manage_firewall): validates
// the lists, stores the app's merge strategies + allowed IPs, and re-derives
// each generated envkey's allowed IPs.
var SetAppAllowedIPs = graphaction.Handler{
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p struct {
			Id string `json:"id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		if g[p.Id] == nil || bodyStr(g[p.Id], "type") != "app" ||
			!graph.NewCtx(g).EnvParentPermissions(p.Id, c.UserID())["app_manage_firewall"] {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			Id                                string         `json:"id"`
			EnvironmentRoleIpsAllowed         map[string]any `json:"environmentRoleIpsAllowed"`
			EnvironmentRoleIpsMergeStrategies map[string]any `json:"environmentRoleIpsMergeStrategies"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		if p.EnvironmentRoleIpsAllowed == nil {
			return res, api.Err("missing environmentRoleIpsAllowed", 422)
		}
		if p.EnvironmentRoleIpsMergeStrategies == nil {
			return res, api.Err("missing environmentRoleIpsMergeStrategies", 422)
		}
		for _, ipsAny := range p.EnvironmentRoleIpsAllowed {
			ips, _ := ipsAny.([]any)
			for _, ipAny := range ips {
				if s, ok := ipAny.(string); ok && !isValidIPOrCIDR(s) {
					return res, api.Err("Invalid IP or CIDR address", 422)
				}
			}
		}
		app := graph.Replace(g, p.Id)
		app.Body["environmentRoleIpsMergeStrategies"] = p.EnvironmentRoleIpsMergeStrategies
		app.Body["environmentRoleIpsAllowed"] = p.EnvironmentRoleIpsAllowed
		app.Body["updatedAt"] = now
		app.UpdatedAt = now
		g[p.Id] = app

		ctx := graph.NewCtx(g)
		for _, ge := range graph.GraphTypes(g)["generatedEnvkeys"] {
			if bodyStr(ge, "appId") != p.Id {
				continue
			}
			env := g[bodyStr(ge, "environmentId")]
			if env == nil {
				continue
			}
			next := graph.Replace(g, bodyStr(ge, "id"))
			if allowed := ctx.AppAllowedIPs(p.Id, bodyStr(env, "environmentRoleId")); allowed != nil {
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
