package graph

import (
	"sort"

	"github.com/envkey/envkey/public/app/server/internal/db"
)

func activeGraphObject(o *db.Object) bool {
	return o != nil && !isDeleted(o) && bodyInt(o, "deletedAt") <= 0
}

// ActiveGeneratedEnvkeysByKeyableParentID mirrors
// getActiveGeneratedEnvkeysByKeyableParentId.
func (c *Ctx) ActiveGeneratedEnvkeysByKeyableParentID() map[string]*db.Object {
	out := map[string]*db.Object{}
	for _, ge := range GraphTypes(c.G)["generatedEnvkeys"] {
		if !activeGraphObject(ge) {
			continue
		}
		out[bodyStr(ge, "keyableParentId")] = ge
	}
	return out
}

// ActiveGeneratedEnvkeysByAppID mirrors getActiveGeneratedEnvkeysByAppId.
func (c *Ctx) ActiveGeneratedEnvkeysByAppID() map[string][]*db.Object {
	out := map[string][]*db.Object{}
	for _, ge := range GraphTypes(c.G)["generatedEnvkeys"] {
		if !activeGraphObject(ge) {
			continue
		}
		appID := bodyStr(ge, "appId")
		out[appID] = append(out[appID], ge)
	}
	return out
}

// SubEnvironmentsByParentID mirrors getSubEnvironmentsByParentEnvironmentId.
func (c *Ctx) SubEnvironmentsByParentID(parentEnvironmentID string) []*db.Object {
	var out []*db.Object
	for _, env := range GraphTypes(c.G)["environments"] {
		if !activeGraphObject(env) || !bodyBool(env, "isSub") ||
			bodyStr(env, "parentEnvironmentId") != parentEnvironmentID {
			continue
		}
		out = append(out, env)
	}
	return out
}

// ConnectedAppEnvironmentsForBlock mirrors getConnectedAppEnvironmentsForBlock:
// app environments whose role/sub-name composite matches a block environment.
func (c *Ctx) ConnectedAppEnvironmentsForBlock(blockID, environmentID string) []*db.Object {
	var blockEnvs []*db.Object
	if environmentID != "" {
		if env := c.G[environmentID]; activeGraphObject(env) && bodyStr(env, "type") == "environment" {
			blockEnvs = append(blockEnvs, env)
		}
	} else {
		for _, env := range c.EnvsByParent[blockID] {
			if activeGraphObject(env) {
				blockEnvs = append(blockEnvs, env)
			}
		}
	}
	composites := map[string]bool{}
	for _, env := range blockEnvs {
		composites[EnvironmentCompositeID(env)] = true
	}
	var out []*db.Object
	for _, app := range c.ConnectedAppsForBlock(blockID) {
		for _, env := range c.EnvsByParent[bodyStr(app, "id")] {
			if activeGraphObject(env) && composites[EnvironmentCompositeID(env)] {
				out = append(out, env)
			}
		}
	}
	return out
}

// ConnectedEnvironments mirrors getConnectedEnvironments.
func (c *Ctx) ConnectedEnvironments(environmentID string) []*db.Object {
	env := c.G[environmentID]
	if env == nil {
		return nil
	}
	var connected []*db.Object
	if ep := c.G[bodyStr(env, "envParentId")]; ep != nil && bodyStr(ep, "type") == "block" {
		connected = append(connected, c.ConnectedAppEnvironmentsForBlock(bodyStr(ep, "id"), environmentID)...)
	}
	connected = append(connected, c.SubEnvironmentsByParentID(environmentID)...)
	base := append([]*db.Object{}, connected...)
	for _, ce := range base {
		if !bodyBool(ce, "isSub") {
			connected = append(connected, c.SubEnvironmentsByParentID(bodyStr(ce, "id"))...)
		}
	}
	return connected
}

// ConnectedActiveGeneratedEnvkeys mirrors getConnectedActiveGeneratedEnvkeys:
// active generated envkeys attached to keyable parents in the environment and
// its connected/sub environments.
func (c *Ctx) ConnectedActiveGeneratedEnvkeys(environmentID string) []*db.Object {
	envIDs := map[string]bool{environmentID: true}
	for _, env := range c.ConnectedEnvironments(environmentID) {
		envIDs[bodyStr(env, "id")] = true
	}
	byKeyableParent := c.ActiveGeneratedEnvkeysByKeyableParentID()
	byType := GraphTypes(c.G)
	seen := map[string]bool{}
	var out []*db.Object
	for _, group := range [][]*db.Object{byType["localKeys"], byType["servers"]} {
		for _, kp := range group {
			if !activeGraphObject(kp) || !envIDs[bodyStr(kp, "environmentId")] {
				continue
			}
			kpID := bodyStr(kp, "id")
			if seen[kpID] {
				continue
			}
			seen[kpID] = true
			if ge := byKeyableParent[kpID]; ge != nil {
				out = append(out, ge)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return bodyStr(out[i], "id") < bodyStr(out[j], "id") })
	return out
}

// DeleteKeyableParentAssociations mirrors getDeleteKeyableParentAssociations.
func (c *Ctx) DeleteKeyableParentAssociations(keyableParentID string) []*db.Object {
	if ge := c.ActiveGeneratedEnvkeysByKeyableParentID()[keyableParentID]; ge != nil {
		return []*db.Object{ge}
	}
	return nil
}

// DeleteEnvironmentAssociations mirrors getDeleteEnvironmentAssociations.
func (c *Ctx) DeleteEnvironmentAssociations(environmentID string) []*db.Object {
	byType := GraphTypes(c.G)
	var out []*db.Object
	for _, group := range [][]*db.Object{byType["localKeys"], byType["servers"]} {
		for _, kp := range group {
			if !activeGraphObject(kp) || bodyStr(kp, "environmentId") != environmentID {
				continue
			}
			out = append(out, kp)
			out = append(out, c.DeleteKeyableParentAssociations(bodyStr(kp, "id"))...)
		}
	}
	for _, env := range byType["environments"] {
		if !activeGraphObject(env) || !bodyBool(env, "isSub") ||
			bodyStr(env, "parentEnvironmentId") != environmentID {
			continue
		}
		out = append(out, env)
		out = append(out, c.DeleteEnvironmentAssociations(bodyStr(env, "id"))...)
	}
	return out
}

// DeleteEnvironmentGraph mirrors getDeleteEnvironmentProducer.
func DeleteEnvironmentGraph(g map[string]*db.Object, environmentID string, now int64) {
	c := NewCtx(g)
	ids := []string{environmentID}
	for _, o := range c.DeleteEnvironmentAssociations(environmentID) {
		ids = append(ids, bodyStr(o, "id"))
	}
	DeleteGraphObjects(g, ids, now)
}

// DeleteKeyableParentGraph mirrors getDeleteKeyableParentProducer.
func DeleteKeyableParentGraph(g map[string]*db.Object, keyableParentID string, now int64) {
	c := NewCtx(g)
	ids := []string{keyableParentID}
	for _, o := range c.DeleteKeyableParentAssociations(keyableParentID) {
		ids = append(ids, bodyStr(o, "id"))
	}
	DeleteGraphObjects(g, ids, now)
}
