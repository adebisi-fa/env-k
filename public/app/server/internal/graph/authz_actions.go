package graph

import (
	"github.com/envkey/envkey/public/app/server/internal/db"
)

// activeObject mirrors authz presence: the object must have the requested type
// (when non-empty), not be deleted, and not be deactivated unless allowed.
func activeObject(c *Ctx, id, typ string, allowDeactivated bool) *db.Object {
	o := c.G[id]
	if o == nil || isDeleted(o) || bodyInt(o, "deletedAt") > 0 {
		return nil
	}
	if typ != "" && bodyStr(o, "type") != typ {
		return nil
	}
	if !allowDeactivated && (bodyInt(o, "deactivatedAt") > 0 || nonzero(o.Body["deactivatedAt"])) {
		return nil
	}
	return o
}

func (c *Ctx) canCreateOrDeleteBaseEnvironments(userID, envParentID string) bool {
	_, role, ok := c.authorizeUser(userID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	envParent := c.G[envParentID]
	if envParent == nil {
		return false
	}
	switch bodyStr(envParent, "type") {
	case "block":
		return c.OrgPermissions(bodyStr(role, "id"))["blocks_manage_environments"]
	case "app":
		return c.EnvParentPermissions(envParentID, userID)["app_manage_environments"]
	default:
		return false
	}
}

func (c *Ctx) canReadAllEnvInherits(userID, envParentID string) bool {
	for _, env := range c.EnvsByParent[envParentID] {
		if isDeleted(env) || bodyInt(env, "deletedAt") > 0 {
			continue
		}
		if !c.EnvironmentPermissions(bodyStr(env, "id"), userID)["read_inherits"] {
			return false
		}
	}
	return true
}

// CanDeleteEnvironment mirrors authz.canDeleteEnvironment.
func (c *Ctx) CanDeleteEnvironment(userID, environmentID string) bool {
	env := activeObject(c, environmentID, "environment", false)
	if env == nil || !c.canReadAllEnvInherits(userID, bodyStr(env, "envParentId")) {
		return false
	}
	if bodyBool(env, "isSub") {
		return c.EnvironmentPermissions(bodyStr(env, "parentEnvironmentId"), userID)["write_branches"]
	}
	return c.canCreateOrDeleteBaseEnvironments(userID, bodyStr(env, "envParentId"))
}

// CanUpdateEnvironmentSettings mirrors the UPDATE_ENVIRONMENT_SETTINGS
// authorizer: base environment under an app with app_manage_environments or
// under a block with blocks_manage_environments.
func (c *Ctx) CanUpdateEnvironmentSettings(userID, environmentID string) bool {
	env := activeObject(c, environmentID, "environment", false)
	if env == nil || bodyBool(env, "isSub") {
		return false
	}
	envParent := c.G[bodyStr(env, "envParentId")]
	if envParent == nil {
		return false
	}
	if bodyStr(envParent, "type") == "app" {
		return c.EnvParentPermissions(bodyStr(env, "envParentId"), userID)["app_manage_environments"]
	}
	if bodyStr(envParent, "type") != "block" {
		return false
	}
	return c.HasOrgPermission(userID, "blocks_manage_environments")
}

// CanCreateOrDeleteVariableGroup mirrors canCreateOrDeleteVariableGroup.
func (c *Ctx) CanCreateOrDeleteVariableGroup(userID, envParentID, subEnvironmentID string) bool {
	envParent := activeObject(c, envParentID, "", true)
	if envParent == nil {
		return false
	}
	if subEnvironmentID != "" {
		if activeObject(c, subEnvironmentID, "environment", false) == nil {
			return false
		}
		return c.EnvironmentPermissions(subEnvironmentID, userID)["write"]
	}
	envs := c.EnvsByParent[envParentID]
	if len(envs) == 0 {
		return false
	}
	for _, env := range envs {
		if isDeleted(env) || bodyInt(env, "deletedAt") > 0 {
			continue
		}
		if !c.EnvironmentPermissions(bodyStr(env, "id"), userID)["write"] {
			return false
		}
	}
	return true
}

// CanDeleteServer mirrors authz.canDeleteServer.
func (c *Ctx) CanDeleteServer(userID, serverID string) bool {
	server := activeObject(c, serverID, "server", false)
	if server == nil {
		return false
	}
	env := activeObject(c, bodyStr(server, "environmentId"), "environment", false)
	if env == nil {
		return false
	}
	if activeObject(c, bodyStr(server, "appId"), "app", false) == nil {
		return false
	}
	return c.EnvironmentPermissions(bodyStr(env, "id"), userID)["read"] &&
		c.EnvParentPermissions(bodyStr(server, "appId"), userID)["app_manage_servers"]
}

// CanRevokeKey mirrors authz.canRevokeKey with generatedEnvkeyId.
func (c *Ctx) CanRevokeKey(userID, generatedEnvkeyID string) bool {
	ge := activeObject(c, generatedEnvkeyID, "generatedEnvkey", false)
	if ge == nil {
		return false
	}
	kpID := bodyStr(ge, "keyableParentId")
	kp := activeObject(c, kpID, "server", false)
	if kp == nil {
		kp = activeObject(c, kpID, "localKey", false)
	}
	if kp == nil {
		return false
	}
	if activeObject(c, bodyStr(kp, "appId"), "app", false) == nil {
		return false
	}
	env := activeObject(c, bodyStr(kp, "environmentId"), "environment", false)
	if env == nil {
		return false
	}
	if !c.EnvironmentPermissions(bodyStr(env, "id"), userID)["read"] {
		return false
	}
	if bodyStr(kp, "type") == "server" {
		return c.EnvParentPermissions(bodyStr(kp, "appId"), userID)["app_manage_servers"]
	}
	return c.EnvParentPermissions(bodyStr(kp, "appId"), userID)["app_manage_local_keys"]
}

// CanRevokeTrustedUserPubkey mirrors authz.canRevokeTrustedUserPubkey: only Org
// Owner/Org Admin, only an active target whose key material is gone, and every
// keyable it signed must still exist.
func (c *Ctx) CanRevokeTrustedUserPubkey(userID, targetID string) bool {
	_, role, ok := c.authorizeUser(userID, []string{"orgUser", "cliUser"})
	if !ok {
		return false
	}
	name := bodyStr(role, "defaultName")
	if name != "Org Owner" && name != "Org Admin" {
		return false
	}
	target := activeObject(c, targetID, "orgUserDevice", true)
	if target == nil {
		target = activeObject(c, targetID, "cliUser", true)
	}
	if target == nil {
		return false
	}
	if len(c.EncryptedByEnvironmentIDs(targetID)) > 0 ||
		len(c.EncryptedByLocalIDs(targetID)) > 0 {
		return false
	}
	for _, id := range c.SignedByIDs(targetID, false) {
		if c.G[id] == nil {
			return false
		}
	}
	return true
}
