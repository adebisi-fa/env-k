package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/rbac"
)

// Ctx is an org graph plus the indexes the permission resolvers need. The TS
// module builds the same indexes through memoize(); building them once per graph
// keeps the resolvers O(1) per lookup instead of rescanning the graph.
//
// Build it from an active graph (no soft-deleted objects) — GetOrgGraph already
// returns one, and the TS computes these indexes from the deleted-filtered graph.
type Ctx struct {
	G               map[string]*db.Object
	AppUserGrants   map[string]*db.Object // userId|appId
	AppBlocks       map[string]*db.Object // appId|blockId
	EnvsByParent    map[string][]*db.Object
	AppRoles        map[string]rbac.AppRole
	OrgRoles        map[string]rbac.OrgRole
	AppRoleEnvRoles map[string]*db.Object // appRoleId|envRoleId
	blocks          []*db.Object
}

func NewCtx(g map[string]*db.Object) *Ctx {
	c := &Ctx{
		G:               g,
		AppUserGrants:   map[string]*db.Object{},
		AppBlocks:       map[string]*db.Object{},
		EnvsByParent:    map[string][]*db.Object{},
		AppRoles:        map[string]rbac.AppRole{},
		OrgRoles:        map[string]rbac.OrgRole{},
		AppRoleEnvRoles: map[string]*db.Object{},
	}
	for _, o := range g {
		switch bodyStr(o, "type") {
		case "appUserGrant":
			c.AppUserGrants[bodyStr(o, "userId")+"|"+bodyStr(o, "appId")] = o
		case "appBlock":
			c.AppBlocks[bodyStr(o, "appId")+"|"+bodyStr(o, "blockId")] = o
		case "environment":
			c.EnvsByParent[bodyStr(o, "envParentId")] = append(c.EnvsByParent[bodyStr(o, "envParentId")], o)
		case "appRole":
			c.AppRoles[bodyStr(o, "id")] = rbac.AppRole{
				Type:                          "appRole",
				IsDefault:                     bodyBool(o, "isDefault"),
				DefaultName:                   bodyStr(o, "defaultName"),
				HasFullEnvironmentPermissions: bodyBool(o, "hasFullEnvironmentPermissions"),
				Permissions:                   bodyStrSlice(o, "permissions"),
				AddPermissions:                bodyStrSlice(o, "addPermissions"),
				RemovePermissions:             bodyStrSlice(o, "removePermissions"),
			}
			if e := bodyStr(o, "extendsRoleId"); e != "" {
				role := c.AppRoles[bodyStr(o, "id")]
				role.ExtendsRoleId = &e
				c.AppRoles[bodyStr(o, "id")] = role
			}
		case "orgRole":
			c.OrgRoles[bodyStr(o, "id")] = rbac.OrgRole{
				Type:              "orgRole",
				IsDefault:         bodyBool(o, "isDefault"),
				DefaultName:       bodyStr(o, "defaultName"),
				Permissions:       bodyStrSlice(o, "permissions"),
				AddPermissions:    bodyStrSlice(o, "addPermissions"),
				RemovePermissions: bodyStrSlice(o, "removePermissions"),
			}
			if e := bodyStr(o, "extendsRoleId"); e != "" {
				role := c.OrgRoles[bodyStr(o, "id")]
				role.ExtendsRoleId = &e
				c.OrgRoles[bodyStr(o, "id")] = role
			}
		case "appRoleEnvironmentRole":
			c.AppRoleEnvRoles[bodyStr(o, "appRoleId")+"|"+bodyStr(o, "environmentRoleId")] = o
		case "block":
			c.blocks = append(c.blocks, o)
		}
	}
	return c
}

// OrgPermissions resolves an org role's permission set.
func (c *Ctx) OrgPermissions(orgRoleID string) map[string]bool {
	return rbac.GetOrgPermissions(c.OrgRoles, orgRoleID)
}

// AppPermissions resolves an app role's permission set.
func (c *Ctx) AppPermissions(appRoleID string) map[string]bool {
	return rbac.GetAppPermissions(c.AppRoles, appRoleID)
}

// OrgRoleOf returns the org role a user (orgUser/cliUser) holds.
func (c *Ctx) OrgRoleOf(userID string) *db.Object {
	user := c.G[userID]
	if user == nil {
		return nil
	}
	return c.G[bodyStr(user, "orgRoleId")]
}

// --- set helpers (permission sets are map[string]bool) ---

func toSet(ps []string) map[string]bool {
	s := make(map[string]bool, len(ps))
	for _, p := range ps {
		s[p] = true
	}
	return s
}

func intersect(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for p := range a {
		if b[p] {
			out[p] = true
		}
	}
	return out
}

func unionOf(sets ...map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, s := range sets {
		for p := range s {
			out[p] = true
		}
	}
	return out
}

// --- graph object body readers (graph objects are decoded db rows) ---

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

func bodyStrSlice(o *db.Object, k string) []string {
	if o == nil {
		return nil
	}
	raw, ok := o.Body[k].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func isDeleted(o *db.Object) bool { return o != nil && o.DeletedAt != nil && *o.DeletedAt > 0 }
