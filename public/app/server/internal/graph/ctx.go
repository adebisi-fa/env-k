package graph

import (
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/rbac"
)

// Ctx is an org graph plus the indexes the permission resolvers need. The TS
// module builds the same indexes through memoize(); building them once per graph
// keeps the resolvers O(1) per lookup instead of rescanning the graph.
//
// Build it from an active graph (no soft-deleted objects) — GetOrgGraph already
// returns one, and the TS computes these indexes from the deleted-filtered graph.
type Ctx struct {
	G                          map[string]*db.Object
	AppUserGrants              map[string]*db.Object // userId|appId
	AppBlocks                  map[string]*db.Object // appId|blockId
	EnvsByParent               map[string][]*db.Object
	AppRoles                   map[string]rbac.AppRole
	OrgRoles                   map[string]rbac.OrgRole
	AppRoleEnvRoles            map[string]*db.Object // appRoleId|envRoleId
	GroupMembershipsByObjectID map[string][]*db.Object
	AppUserGroups              map[string]*db.Object // appId|userGroupId
	AppGroupUserGroups         map[string]*db.Object // appGroupId|userGroupId
	AppGroupUsers              map[string]*db.Object // appGroupId|userId
	AppBlockGroups             map[string]*db.Object // appId|blockGroupId
	AppGroupBlocks             map[string]*db.Object // appGroupId|blockId
	AppGroupBlockGroups        map[string]*db.Object // appGroupId|blockGroupId
	blocks                     []*db.Object
}

func NewCtx(g map[string]*db.Object) *Ctx {
	c := &Ctx{
		G:                          g,
		AppUserGrants:              map[string]*db.Object{},
		AppBlocks:                  map[string]*db.Object{},
		EnvsByParent:               map[string][]*db.Object{},
		AppRoles:                   map[string]rbac.AppRole{},
		OrgRoles:                   map[string]rbac.OrgRole{},
		AppRoleEnvRoles:            map[string]*db.Object{},
		GroupMembershipsByObjectID: map[string][]*db.Object{},
		AppUserGroups:              map[string]*db.Object{},
		AppGroupUserGroups:         map[string]*db.Object{},
		AppGroupUsers:              map[string]*db.Object{},
		AppBlockGroups:             map[string]*db.Object{},
		AppGroupBlocks:             map[string]*db.Object{},
		AppGroupBlockGroups:        map[string]*db.Object{},
	}
	putActive := func(m map[string]*db.Object, key string, o *db.Object) {
		if existing := m[key]; existing == nil || (isDeleted(existing) && !isDeleted(o)) {
			m[key] = o
		}
	}
	for _, o := range g {
		switch bodyStr(o, "type") {
		case "appUserGrant":
			key := bodyStr(o, "userId") + "|" + bodyStr(o, "appId")
			putActive(c.AppUserGrants, key, o)
		case "appBlock":
			putActive(c.AppBlocks, bodyStr(o, "appId")+"|"+bodyStr(o, "blockId"), o)
		case "groupMembership":
			objectID := bodyStr(o, "objectId")
			c.GroupMembershipsByObjectID[objectID] = append(c.GroupMembershipsByObjectID[objectID], o)
		case "appUserGroup":
			putActive(c.AppUserGroups, bodyStr(o, "appId")+"|"+bodyStr(o, "userGroupId"), o)
		case "appGroupUserGroup":
			putActive(c.AppGroupUserGroups, bodyStr(o, "appGroupId")+"|"+bodyStr(o, "userGroupId"), o)
		case "appGroupUser":
			putActive(c.AppGroupUsers, bodyStr(o, "appGroupId")+"|"+bodyStr(o, "userId"), o)
		case "appBlockGroup":
			putActive(c.AppBlockGroups, bodyStr(o, "appId")+"|"+bodyStr(o, "blockGroupId"), o)
		case "appGroupBlock":
			putActive(c.AppGroupBlocks, bodyStr(o, "appGroupId")+"|"+bodyStr(o, "blockId"), o)
		case "appGroupBlockGroup":
			putActive(c.AppGroupBlockGroups, bodyStr(o, "appGroupId")+"|"+bodyStr(o, "blockGroupId"), o)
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

// HasOrgPermission mirrors authz.hasOrgPermission: the user must be an active
// orgUser or cliUser whose org role grants the permission.
func (c *Ctx) HasOrgPermission(userID, permission string) bool {
	_, role, ok := c.authorizeUser(userID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	return c.OrgPermissions(bodyStr(role, "id"))[permission]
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

// value reads a graph-object field. The TS query spreads the row columns onto
// every object it returns, so a field may live in the body or be a column.
func value(o *db.Object, k string) (any, bool) {
	if o == nil {
		return nil, false
	}
	if v, ok := o.Body[k]; ok {
		return v, true
	}
	switch k {
	case "pkey":
		return o.Pkey, true
	case "skey":
		return o.Skey, true
	case "createdAt":
		return o.CreatedAt, true
	case "updatedAt":
		return o.UpdatedAt, true
	case "deletedAt":
		if o.DeletedAt != nil {
			return *o.DeletedAt, true
		}
		if o.FromDB {
			return int64(0), true
		}
	case "orderIndex":
		if o.OrderIndex != nil {
			return *o.OrderIndex, true
		}
	case "secondaryIndex":
		if o.SecondaryIndex != nil {
			return *o.SecondaryIndex, true
		}
	case "tertiaryIndex":
		if o.TertiaryIndex != nil {
			return *o.TertiaryIndex, true
		}
	}
	return nil, false
}

// rowColumns is the column half of an object, as the TS spreads it.
func rowColumns(o *db.Object) map[string]any {
	out := map[string]any{"pkey": o.Pkey, "skey": o.Skey,
		"createdAt": o.CreatedAt, "updatedAt": o.UpdatedAt}
	if o.DeletedAt != nil {
		out["deletedAt"] = *o.DeletedAt
	} else if o.FromDB {
		out["deletedAt"] = int64(0)
	}
	if o.OrderIndex != nil {
		out["orderIndex"] = *o.OrderIndex
	}
	if o.SecondaryIndex != nil {
		out["secondaryIndex"] = *o.SecondaryIndex
	}
	if o.TertiaryIndex != nil {
		out["tertiaryIndex"] = *o.TertiaryIndex
	}
	return out
}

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
