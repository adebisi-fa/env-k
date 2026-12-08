package graph

import "github.com/envkey/envkey/public/app/server-go/internal/db"

// Org returns the org object from the graph (getOrg).
func (c *Ctx) Org() *db.Object {
	for _, o := range c.G {
		if bodyStr(o, "type") == "org" {
			return o
		}
	}
	return nil
}

// AppAllowedIPs mirrors getAppAllowedIps: the allowed IPs for an app's
// environment role, merged with the org-level list by the app's per-role
// strategy (absent = inherit org, override = app only, extend = org + app).
func (c *Ctx) AppAllowedIPs(appID, environmentRoleID string) []any {
	org := c.Org()
	app := c.G[appID]

	orgIPs := mapValue(org, "environmentRoleIpsAllowed", environmentRoleID)
	if app == nil {
		return orgIPs
	}
	strategies, _ := app.Body["environmentRoleIpsMergeStrategies"].(map[string]any)
	strategy, _ := strategies[environmentRoleID].(string)
	appIPs := mapValue(app, "environmentRoleIpsAllowed", environmentRoleID)

	switch strategy {
	case "override":
		return appIPs
	case "extend":
		if appIPs == nil {
			return orgIPs
		}
		if orgIPs == nil {
			return nil
		}
		out := make([]any, 0, len(orgIPs)+len(appIPs))
		return append(append(out, orgIPs...), appIPs...)
	default:
		return orgIPs
	}
}

// mapValue returns body[field][key] as []any, nil when absent.
func mapValue(o *db.Object, field, key string) []any {
	if o == nil {
		return nil
	}
	m, _ := o.Body[field].(map[string]any)
	if m == nil {
		return nil
	}
	v, _ := m[key].([]any)
	return v
}
