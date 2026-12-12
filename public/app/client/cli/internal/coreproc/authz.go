package coreproc

import (
	"sort"
	"strings"
)

// Object type names used by the write clusters.
const (
	TypeApp             = "app"
	TypeBlock           = "block"
	TypeEnvironment     = "environment"
	TypeOrgUser         = "orgUser"
	TypeCliUser         = "cliUser"
	TypeOrgUserDevice   = "orgUserDevice"
	TypeGroup           = "group"
	TypeGroupMembership = "groupMembership"
	TypeOrgRole         = "orgRole"
	TypeAppRole         = "appRole"
	TypeEnvironmentRole = "environmentRole"
	TypeAppUserGrant    = "appUserGrant"
	TypeAppUserGroup    = "appUserGroup"
	TypeIncludedAppRole = "includedAppRole"
	TypeAppRoleEnvRole  = "appRoleEnvironmentRole"

	// Key-distribution objects (task 7.3b).
	TypeInvite             = "invite"
	TypeDeviceGrant        = "deviceGrant"
	TypeRecoveryKey        = "recoveryKey"
	TypeLocalKey           = "localKey"
	TypeServer             = "server"
	TypeGeneratedEnvkey    = "generatedEnvkey"
	TypeAppBlock           = "appBlock"
	TypeAppBlockGroup      = "appBlockGroup"
	TypeAppGroupBlock      = "appGroupBlock"
	TypeAppGroupBlockGroup = "appGroupBlockGroup"
	TypeAppGroupUser       = "appGroupUser"
	TypeAppGroupUserGroup  = "appGroupUserGroup"
)

// ordered returns objects of a type in graphTypes order: orderIndex when
// present, otherwise createdAt, with name/id tie-breakers so map iteration can
// never leak into output.
func (g Graph) ordered(objectTypes ...string) []Obj {
	want := map[string]bool{}
	for _, t := range objectTypes {
		want[t] = true
	}
	out := make([]Obj, 0)
	for _, o := range g {
		if want[o.Type] {
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		ka, kb := a.CreatedAt, b.CreatedAt
		if a.OrderIndex != nil {
			ka = *a.OrderIndex
		}
		if b.OrderIndex != nil {
			kb = *b.OrderIndex
		}
		if ka != kb {
			return ka < kb
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out
}

// Blocks returns blocks in graphTypes order.
func (g Graph) Blocks() []Obj { return g.ordered(TypeBlock) }

// Groups returns teams/groups in graphTypes order.
func (g Graph) Groups() []Obj { return g.ordered(TypeGroup) }

// GroupMemberships returns memberships in graphTypes order.
func (g Graph) GroupMemberships() []Obj { return g.ordered(TypeGroupMembership) }

// OrgUserDevices returns devices in graphTypes order.
func (g Graph) OrgUserDevices() []Obj { return g.ordered(TypeOrgUserDevice) }

// CliUsers returns CLI users in graphTypes order.
func (g Graph) CliUsers() []Obj { return g.ordered(TypeCliUser) }

// OrgRoles returns org roles in graphTypes order.
func (g Graph) OrgRoles() []Obj { return g.ordered(TypeOrgRole) }

// AppRoles returns app roles in graphTypes order.
func (g Graph) AppRoles() []Obj { return g.ordered(TypeAppRole) }

// EnvironmentRoles returns environment roles in orderIndex order.
func (g Graph) EnvironmentRoles() []Obj { return g.ordered(TypeEnvironmentRole) }

// FindBlock mirrors lib/args.ts findBlock (case-insensitive name or id).
func (g Graph) FindBlock(nameOrID string) *Obj { return g.Block(nameOrID) }

// Group finds a group by id or case-insensitive name.
func (g Graph) Group(nameOrID string) *Obj {
	if o, ok := g[nameOrID]; ok && o.Type == TypeGroup {
		copy := o
		return &copy
	}
	for _, o := range g.Groups() {
		if strings.EqualFold(o.Name, nameOrID) {
			copy := o
			return &copy
		}
	}
	return nil
}

// FindGroup is the explicit-name alias used by the command layer.
func (g Graph) FindGroup(nameOrID string) *Obj { return g.Group(nameOrID) }

// FindCliUser mirrors lib/args.ts findCliUser.
func (g Graph) FindCliUser(nameOrID string) *Obj {
	for _, o := range g.CliUsers() {
		if o.ID == nameOrID || o.Name == nameOrID {
			copy := o
			return &copy
		}
	}
	return nil
}

// --- app permissions ------------------------------------------------------

var appAllPermissions = map[string]bool{
	"app_read": true, "app_rename": true, "app_manage_settings": true,
	"app_manage_users": true, "app_approve_user_devices": true,
	"app_manage_cli_users": true, "app_read_own_locals": true,
	"app_read_user_locals": true, "app_read_user_locals_history": true,
	"app_write_user_locals": true, "app_manage_blocks": true,
	"app_manage_environments": true, "app_manage_servers": true,
	"app_manage_local_keys": true, "app_read_logs": true,
	"app_manage_included_roles": true, "app_manage_firewall": true,
}

// AppPermissions mirrors graph.getAppPermissions.
func (g Graph) AppPermissions(appRoleID string) map[string]bool {
	return g.appPermissions(appRoleID, map[string]bool{})
}

func (g Graph) appPermissions(appRoleID string, seen map[string]bool) map[string]bool {
	role, ok := g[appRoleID]
	if !ok || role.Type != TypeAppRole || seen[appRoleID] {
		return map[string]bool{}
	}
	seen[appRoleID] = true
	if role.IsDefault {
		switch role.DefaultName {
		case "Admin", "Org Admin", "Org Owner":
			return appAllPermissions
		case "DevOps":
			return map[string]bool{
				"app_read": true, "app_manage_local_keys": true,
				"app_read_own_locals": true, "app_manage_blocks": true,
				"app_manage_servers": true,
			}
		default:
			return map[string]bool{
				"app_read": true, "app_manage_local_keys": true,
				"app_read_own_locals": true,
			}
		}
	}
	perms := map[string]bool{}
	for _, p := range role.Permissions {
		perms[p] = true
	}
	if role.ExtendsRoleID != "" {
		parent := g.appPermissions(role.ExtendsRoleID, seen)
		perms = make(map[string]bool, len(parent))
		for p, v := range parent {
			perms[p] = v
		}
		for _, p := range role.RemovePermissions {
			delete(perms, p)
		}
	}
	for _, p := range role.AddPermissions {
		perms[p] = true
	}
	return perms
}

// HasAppPermission mirrors authz.hasAppPermission for user accounts.
func (g Graph) HasAppPermission(userID, appID, permission string) bool {
	role := g.AppRoleForUser(appID, userID)
	if role == nil {
		return false
	}
	return g.AppPermissions(role.ID)[permission]
}

// AppRoleForGroup mirrors graph.getAppRoleForUserGroup.
func (g Graph) AppRoleForGroup(appID, groupID string) *Obj {
	var best *Obj
	var bestID string
	for _, grant := range g.ordered(TypeAppUserGroup) {
		if grant.AppID != appID || grant.GroupID != groupID ||
			grant.DeletedAt != 0 || grant.AppRoleID == "" {
			continue
		}
		if role, ok := g[grant.AppRoleID]; ok && role.Type == TypeAppRole {
			if best == nil || grant.ID > bestID {
				copy := role
				best = &copy
				bestID = grant.ID
			}
		}
	}
	return best
}

// --- environment permissions ---------------------------------------------

var envFullPermissions = map[string]bool{
	"read": true, "read_inherits": true, "read_meta": true,
	"read_history": true, "write": true, "write_branches": true,
	"read_branches": true, "read_branches_inherits": true,
	"read_branches_meta": true, "read_branches_history": true,
}

var envReadWritePermissions = map[string]bool{
	"read": true, "read_inherits": true, "read_meta": true,
	"read_history": true, "write": true, "read_branches": true,
	"read_branches_inherits": true, "read_branches_meta": true,
	"read_branches_history": true,
}

var envMetaOnlyPermissions = map[string]bool{
	"read_inherits": true, "read_meta": true, "read_branches_inherits": true,
	"read_branches_meta": true,
}

// appRoleResolver resolves an app role for an actor (user or accessParams).
type appRoleResolver func(appID string) *Obj

// AccessParams is Model.AccessParams: the invite/device-grant access a new
// keyable will have before it exists as a graph user.
type AccessParams struct {
	OrgRoleID        string
	AppUserGrants    []AccessGrant
	HasAppUserGrants bool
	UserGroupIDs     []string
}

// AccessGrant is one invite app grant.
type AccessGrant struct {
	AppID     string
	AppRoleID string
}

// EnvPermissions mirrors graph.getEnvironmentPermissions for user accounts.
func (g Graph) EnvPermissions(userID, environmentID string) map[string]bool {
	return g.envPermissionsWith(g.userOrgRoleID(userID), func(appID string) *Obj {
		return g.AppRoleForUser(appID, userID)
	}, environmentID)
}

// EnvPermissionsForAccess mirrors getEnvironmentPermissions with accessParams.
func (g Graph) EnvPermissionsForAccess(access AccessParams, environmentID string) map[string]bool {
	return g.envPermissionsWith(access.OrgRoleID, func(appID string) *Obj {
		return g.AppRoleForAccess(access, appID)
	}, environmentID)
}

// AppRoleForAccess mirrors getAppRoleForUserOrInvitee(accessParams): the
// org role's auto app role, then explicit app grants, then user-group grants.
// Like TS, an accessParams object that carries appUserGrants (even empty)
// does not fall through to the userGroupIds branch.
func (g Graph) AppRoleForAccess(access AccessParams, appID string) *Obj {
	if role, ok := g[access.OrgRoleID]; ok && role.Type == TypeOrgRole && role.AutoAppRoleID != "" {
		if appRole, ok := g[role.AutoAppRoleID]; ok && appRole.Type == TypeAppRole {
			copy := appRole
			return &copy
		}
	}
	if access.HasAppUserGrants {
		for _, grant := range access.AppUserGrants {
			if grant.AppID != appID || grant.AppRoleID == "" {
				continue
			}
			if appRole, ok := g[grant.AppRoleID]; ok && appRole.Type == TypeAppRole {
				copy := appRole
				return &copy
			}
		}
		return nil
	}
	// TS iterates accessParams.userGroupIds in order and keeps the first, then
	// only replaces it when both roles carry orderIndex and the new one is
	// lower (undefined orderIndex never compares true).
	assocs := map[string]Obj{}
	for _, aug := range g.ordered(TypeAppUserGroup) {
		if aug.DeletedAt == 0 && aug.AppRoleID != "" {
			assocs[aug.AppID+"|"+aug.UserGroupID] = aug
		}
	}
	var best *Obj
	var bestOrder int64
	hasOrder := false
	for _, groupID := range access.UserGroupIDs {
		aug, ok := assocs[appID+"|"+groupID]
		if !ok {
			continue
		}
		appRole, ok := g[aug.AppRoleID]
		if !ok || appRole.Type != TypeAppRole {
			continue
		}
		if best == nil {
			copy := appRole
			best = &copy
			if appRole.OrderIndex != nil {
				bestOrder = *appRole.OrderIndex
				hasOrder = true
			}
			continue
		}
		if appRole.OrderIndex != nil && hasOrder && *appRole.OrderIndex < bestOrder {
			copy := appRole
			best = &copy
			bestOrder = *appRole.OrderIndex
		}
	}
	return best
}

func (g Graph) envPermissionsWith(orgRoleID string, appRoleFor appRoleResolver, environmentID string) map[string]bool {
	env, ok := g[environmentID]
	if !ok || env.Type != TypeEnvironment {
		return map[string]bool{}
	}
	parent, ok := g[env.EnvParentID]
	if !ok {
		return map[string]bool{}
	}

	var perms map[string]bool
	switch parent.Type {
	case TypeApp:
		appRole := appRoleFor(parent.ID)
		if appRole == nil {
			return map[string]bool{}
		}
		perms = g.appRoleEnvPermissions(*appRole, env.EnvironmentRoleID)
	case TypeBlock:
		orgPerms := g.OrgPermissions(orgRoleID)
		switch {
		case orgPerms["blocks_write_envs_all"]:
			perms = envFullPermissions
		case orgPerms["blocks_read_all"]:
			perms = map[string]bool{}
			for k, v := range envReadWritePermissions {
				if !strings.HasPrefix(k, "write") {
					perms[k] = v
				}
			}
		case orgPerms["blocks_write_envs_permitted"]:
			perms = g.connectedBlockPermissionsWith(parent.ID, env.EnvironmentRoleID, appRoleFor)
		default:
			perms = map[string]bool{}
		}
	}
	if perms == nil {
		return map[string]bool{}
	}
	// Copy: the matrix constants above are shared and sub filtering mutates.
	permsCopy := make(map[string]bool, len(perms))
	for p, v := range perms {
		permsCopy[p] = v
	}
	perms = permsCopy

	// Sub-environment permissions must be explicitly granted, then map back to
	// the generic names.
	if env.IsSub {
		if perms["write"] && !perms["write_branches"] {
			delete(perms, "write")
		}
		if perms["read"] && !perms["read_branches"] {
			delete(perms, "read")
		}
		if perms["read_meta"] && !perms["read_branches_meta"] {
			delete(perms, "read_meta")
		}
		if perms["read_inherits"] && !perms["read_branches_inherits"] {
			delete(perms, "read_inherits")
		}
		if perms["read_history"] && !perms["read_branches_history"] {
			delete(perms, "read_history")
		}
		mapped := map[string]bool{}
		for p := range perms {
			switch p {
			case "read_branches":
				mapped["read"] = true
			case "read_branches_history":
				mapped["read_history"] = true
			case "write_branches":
				mapped["write"] = true
			case "read_branches_inherits":
				mapped["read_inherits"] = true
			case "read_branches_meta":
				mapped["read_meta"] = true
			default:
				mapped[p] = true
			}
		}
		perms = mapped
	}
	return perms
}

// UserOrgRoleID exports userOrgRoleID for the invite/grant wrapping paths.
func (g Graph) UserOrgRoleID(userID string) string { return g.userOrgRoleID(userID) }

func (g Graph) userOrgRoleID(userID string) string {
	if user := g.OrgUser(userID); user != nil {
		return user.OrgRoleID
	}
	if user := g.FindCliUser(userID); user != nil {
		return user.OrgRoleID
	}
	return ""
}

func (g Graph) appRoleEnvPermissions(appRole Obj, environmentRoleID string) map[string]bool {
	envRole, ok := g[environmentRoleID]
	if !ok || envRole.Type != TypeEnvironmentRole {
		return map[string]bool{}
	}
	if appRole.HasFullEnvPermissions {
		return envFullPermissions
	}
	if appRole.IsDefault && envRole.IsDefault {
		switch appRole.DefaultName {
		case "DevOps":
			return envFullPermissions
		case "Developer":
			switch envRole.DefaultName {
			case "Development", "Staging":
				return envReadWritePermissions
			case "Production":
				return envMetaOnlyPermissions
			}
		}
		return map[string]bool{}
	}
	for _, rel := range g.ordered(TypeAppRoleEnvRole) {
		if rel.AppRoleID == appRole.ID && rel.EnvironmentRoleID == environmentRoleID {
			perms := map[string]bool{"read_inherits": true}
			for _, p := range rel.Permissions {
				perms[p] = true
			}
			return perms
		}
	}
	return map[string]bool{}
}

// connectedBlockPermissions mirrors the intersection logic for org roles that
// can only write permitted block environments.
func (g Graph) connectedBlockPermissions(blockID, userID, environmentRoleID string) map[string]bool {
	return g.connectedBlockPermissionsWith(blockID, environmentRoleID, func(appID string) *Obj {
		return g.AppRoleForUser(appID, userID)
	})
}

func (g Graph) connectedBlockPermissionsWith(blockID, environmentRoleID string, appRoleFor appRoleResolver) map[string]bool {
	connected := map[string]bool{}
	for _, app := range g.ConnectedAppsForBlock(blockID) {
		connected[app.ID] = true
	}
	writePerms := map[string]bool{}
	readPerms := map[string]bool{}
	first := true
	for appID := range connected {
		for _, env := range g.EnvironmentsByEnvParentID()[appID] {
			if env.IsSub || env.EnvironmentRoleID != environmentRoleID {
				continue
			}
			appRole := appRoleFor(appID)
			appPerms := map[string]bool{}
			if appRole != nil {
				appPerms = g.appRoleEnvPermissions(*appRole, env.EnvironmentRoleID)
			}
			envWrite := map[string]bool{}
			envRead := map[string]bool{}
			for p := range appPerms {
				if p == "write" || p == "write_branches" {
					envWrite[p] = true
				} else {
					envRead[p] = true
				}
			}
			if first {
				writePerms = envWrite
				readPerms = envRead
				first = false
			} else {
				for p := range writePerms {
					if !envWrite[p] {
						delete(writePerms, p)
					}
				}
				for p := range envRead {
					readPerms[p] = true
				}
			}
		}
	}
	perms := map[string]bool{}
	for p := range writePerms {
		perms[p] = true
	}
	for p := range readPerms {
		perms[p] = true
	}
	return perms
}

// EnvParentPermissions mirrors graph.getEnvParentPermissions for user
// accounts: app → the user's app role permissions; block → the intersection
// of connected apps' app role permissions
// (getConnectedAppPermissionsIntersectionForBlock — an app where the user has
// no role contributes the empty set, emptying the intersection).
func (g Graph) EnvParentPermissions(envParentID, userID string) map[string]bool {
	parent, ok := g[envParentID]
	if !ok {
		return map[string]bool{}
	}
	switch parent.Type {
	case TypeApp:
		appRole := g.AppRoleForUser(parent.ID, userID)
		if appRole == nil {
			return map[string]bool{}
		}
		return g.AppPermissions(appRole.ID)
	case TypeBlock:
		perms := map[string]bool{}
		first := true
		for _, app := range g.ConnectedAppsForBlock(parent.ID) {
			appPerms := map[string]bool{}
			if appRole := g.AppRoleForUser(app.ID, userID); appRole != nil {
				appPerms = g.AppPermissions(appRole.ID)
			}
			if first {
				perms = appPerms
				first = false
				continue
			}
			for p := range perms {
				if !appPerms[p] {
					delete(perms, p)
				}
			}
		}
		return perms
	}
	return map[string]bool{}
}

func (g Graph) userExists(userID string) bool {
	u, ok := g[userID]
	return ok && (u.Type == TypeOrgUser || u.Type == TypeCliUser)
}

// LogsAuthzParams is the authorization-relevant subset of
// Api.Net.ApiParamTypes["FetchLogs"].
type LogsAuthzParams struct {
	LoggableTypes []string
	OrgIDs        []string
	UserIDs       []string
	DeviceIDs     []string
	TargetIDs     []string
}

// CanFetchLogs mirrors authz.canFetchLogs
// (core/src/lib/graph/authz/authorizers/logs.ts). Target-scoped users with
// app_read_logs may read the logs for their environment parent; org-scoped
// requests require org_read_logs.
func (g Graph) CanFetchLogs(currentUserID, currentOrgID string, params LogsAuthzParams) bool {
	user, ok := g[currentUserID]
	if !ok || (user.Type != TypeOrgUser && user.Type != TypeCliUser) ||
		user.DeactivatedAt != 0 || user.DeletedAt != 0 {
		return false
	}
	role, ok := g[user.OrgRoleID]
	if !ok || role.Type != TypeOrgRole {
		return false
	}
	orgPerms := g.OrgPermissions(user.OrgRoleID)

	if len(params.LoggableTypes) == 0 {
		if len(params.OrgIDs) == 0 {
			return orgPerms["self_hosted_read_host_logs"]
		}
		if len(params.OrgIDs) == 1 && params.OrgIDs[0] == currentOrgID {
			return orgPerms["org_read_logs"]
		}
		return orgPerms["self_hosted_read_host_logs"]
	}

	if orgPerms["org_read_logs"] {
		return true
	}
	if (len(params.UserIDs) > 0 || len(params.DeviceIDs) > 0) && len(params.TargetIDs) == 0 {
		return false
	}
	if len(params.TargetIDs) > 0 {
		for _, targetID := range params.TargetIDs {
			target, ok := g[targetID]
			if !ok {
				base := strings.SplitN(targetID, "|", 2)[0]
				target, ok = g[base]
			}
			if !ok {
				return false
			}
			switch target.Type {
			case TypeEnvironment:
				return g.EnvParentPermissions(target.EnvParentID, currentUserID)["app_read_logs"]
			case TypeBlock, TypeApp:
				return g.EnvParentPermissions(targetID, currentUserID)["app_read_logs"]
			case TypeCliUser, TypeOrgUser:
				return false
			default:
				return false
			}
		}
	}
	return true
}

// CanReadLocals mirrors authz.canReadLocals.
func (g Graph) CanReadLocals(currentUserID, envParentID, localsUserID string) bool {
	if !g.userExists(currentUserID) {
		return false
	}
	parent, ok := g[envParentID]
	if !ok || (parent.Type != TypeApp && parent.Type != TypeBlock) {
		return false
	}
	orgPerms := g.OrgPermissions(g.userOrgRoleID(currentUserID))
	canReadOrgBlock := parent.Type == TypeBlock && orgPerms["blocks_read_all"]
	perms := g.EnvParentPermissions(envParentID, currentUserID)
	if currentUserID == localsUserID {
		return canReadOrgBlock || perms["app_read_own_locals"]
	}
	return canReadOrgBlock || perms["app_read_user_locals"]
}

// CanUpdateLocals mirrors authz.canUpdateLocals.
func (g Graph) CanUpdateLocals(currentUserID, envParentID, localsUserID string) bool {
	if !g.userExists(currentUserID) {
		return false
	}
	parent, ok := g[envParentID]
	if !ok || (parent.Type != TypeApp && parent.Type != TypeBlock) {
		return false
	}
	// ensure locals user can read their own locals
	if !g.CanReadLocals(localsUserID, envParentID, localsUserID) {
		return false
	}
	if currentUserID == localsUserID {
		return true
	}
	orgPerms := g.OrgPermissions(g.userOrgRoleID(currentUserID))
	if parent.Type == TypeBlock && orgPerms["blocks_write_envs_all"] {
		return true
	}
	return g.EnvParentPermissions(envParentID, currentUserID)["app_write_user_locals"]
}

// CanReadEnv / CanUpdateEnv / CanReadEnvMeta mirror the authorizers.
func (g Graph) CanReadEnv(userID, environmentID string) bool {
	return g.EnvPermissions(userID, environmentID)["read"]
}

func (g Graph) CanUpdateEnv(userID, environmentID string) bool {
	return g.EnvPermissions(userID, environmentID)["write"]
}

func (g Graph) CanReadEnvMeta(userID, environmentID string) bool {
	return g.EnvPermissions(userID, environmentID)["read_meta"]
}

// CanCreateSubEnvironment mirrors authz.canCreateSubEnvironment.
func (g Graph) CanCreateSubEnvironment(userID, parentEnvironmentID string) bool {
	env, ok := g[parentEnvironmentID]
	if !ok || env.Type != TypeEnvironment || env.IsSub {
		return false
	}
	return g.EnvPermissions(userID, parentEnvironmentID)["write_branches"]
}

// CanCreateSubEnvironmentsForEnvParent mirrors the scope filter.
func (g Graph) CanCreateSubEnvironmentsForEnvParent(userID, envParentID string) bool {
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if !env.IsSub && g.CanCreateSubEnvironment(userID, env.ID) {
			return true
		}
	}
	return false
}

// CanCreateApp / CanCreateBlock mirror the org-permission checks.
func (g Graph) CanCreateApp(userID string) bool {
	return g.HasOrgPermission(userID, "apps_create")
}

func (g Graph) CanCreateBlock(userID string) bool {
	return g.HasOrgPermission(userID, "blocks_create")
}

func (g Graph) CanManageUserGroups(userID string) bool {
	return g.HasOrgPermission(userID, "org_manage_teams")
}

// --- access grants --------------------------------------------------------

// CanGrantAppAccess mirrors authz.canGrantAppAccess without a user type.
func (g Graph) CanGrantAppAccess(userID, appID string) bool {
	role := g.AppRoleForUser(appID, userID)
	if role == nil {
		return false
	}
	perms := g.AppPermissions(role.ID)
	return perms["app_manage_users"] || perms["app_manage_cli_users"]
}

// AccessGrantableApps mirrors authz.getAccessGrantableApps.
func (g Graph) AccessGrantableApps(userID string) []Obj {
	out := []Obj{}
	for _, app := range g.Apps() {
		if g.CanGrantAppAccess(userID, app.ID) {
			out = append(out, app)
		}
	}
	return out
}

func (g Graph) includedAppRole(appID, appRoleID string) bool {
	for _, o := range g {
		if o.Type == TypeIncludedAppRole && o.AppID == appID && o.AppRoleID == appRoleID {
			return true
		}
	}
	return false
}

// CanGrantAppRoleToOrgRole mirrors the authorizer's org-role gate.
func (g Graph) CanGrantAppRoleToOrgRole(currentUserID, appID, orgRoleID, appRoleID string) bool {
	if !g.CanGrantAppAccess(currentUserID, appID) {
		return false
	}
	targetAppRole, ok := g[appRoleID]
	if !ok || targetAppRole.Type != TypeAppRole {
		return false
	}
	currentRole := g.AppRoleForUser(appID, currentUserID)
	if currentRole == nil {
		return false
	}
	targetOrgRole, ok := g[orgRoleID]
	if !ok || targetOrgRole.Type != TypeOrgRole || targetOrgRole.AutoAppRoleID != "" {
		return false
	}
	if !targetAppRole.DefaultAllApps && !g.includedAppRole(appID, appRoleID) {
		return false
	}
	return contains(currentRole.CanManageAppRoleIDs, targetAppRole.ID)
}

// CanGrantAppRoleToUser mirrors authz.canGrantAppRoleToUser.
func (g Graph) CanGrantAppRoleToUser(currentUserID, appID, targetUserID, appRoleID string) bool {
	target := g.OrgUser(targetUserID)
	if target == nil {
		if cli := g.FindCliUser(targetUserID); cli != nil {
			target = cli
		} else {
			return false
		}
	}
	if !g.CanGrantAppRoleToOrgRole(currentUserID, appID, target.OrgRoleID, appRoleID) {
		return false
	}
	currentRole := g.AppRoleForUser(appID, currentUserID)
	if currentRole == nil {
		return false
	}
	existing := g.AppRoleForUser(appID, targetUserID)
	if existing != nil {
		if existing.ID == appRoleID {
			return false
		}
		if !contains(currentRole.CanManageAppRoleIDs, existing.ID) {
			return false
		}
	}
	return true
}

// CanGrantAppRoleToUserGroup mirrors authz.canGrantAppRoleToUserGroup.
func (g Graph) CanGrantAppRoleToUserGroup(currentUserID, appID, groupID, appRoleID string) bool {
	group := g.Group(groupID)
	if group == nil || group.ObjectType != TypeOrgUser {
		return false
	}
	currentRole := g.AppRoleForUser(appID, currentUserID)
	if currentRole == nil {
		return false
	}
	if !g.HasAppPermission(currentUserID, appID, "app_manage_users") {
		return false
	}
	if !contains(currentRole.CanManageAppRoleIDs, appRoleID) {
		return false
	}
	existing := g.AppRoleForGroup(appID, groupID)
	if existing != nil {
		if existing.ID == appRoleID {
			return false
		}
		if !contains(currentRole.CanManageAppRoleIDs, existing.ID) {
			return false
		}
	}
	return true
}

// AccessGrantableAppRolesForUser mirrors the scope helper: app roles that the
// current user can grant to the target user.
func (g Graph) AccessGrantableAppRolesForUser(currentUserID, appID, targetUserID string) []Obj {
	out := []Obj{}
	for _, role := range g.AppRoles() {
		if g.CanGrantAppRoleToUser(currentUserID, appID, targetUserID, role.ID) {
			out = append(out, role)
		}
	}
	return out
}

// AccessGrantableUsersForApp mirrors the scope helper.
func (g Graph) AccessGrantableUsersForApp(currentUserID, appID string) []Obj {
	out := []Obj{}
	for _, user := range append(g.OrgUsers(), g.CliUsers()...) {
		if len(g.AccessGrantableAppRolesForUser(currentUserID, appID, user.ID)) > 0 {
			out = append(out, user)
		}
	}
	return out
}

// AccessGrantableUserGroupsForApp mirrors the scope helper.
func (g Graph) AccessGrantableUserGroupsForApp(currentUserID, appID string) []Obj {
	out := []Obj{}
	for _, group := range g.Groups() {
		if group.ObjectType != TypeOrgUser {
			continue
		}
		grantable := false
		for _, role := range g.AppRoles() {
			if g.CanGrantAppRoleToUserGroup(currentUserID, appID, group.ID, role.ID) {
				grantable = true
				break
			}
		}
		if grantable {
			out = append(out, group)
		}
	}
	return out
}

// EnvironmentChoice is one autocomplete entry from lib/args.ts
// getEnvironmentChoices.
type EnvironmentChoice struct {
	Name    string
	Message string
}

// ReadableEnvironments returns every environment the user can read.
func (g Graph) ReadableEnvironments(userID, envParentID string) []Obj {
	out := []Obj{}
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if g.CanReadEnv(userID, env.ID) {
			out = append(out, env)
		}
	}
	return out
}

// EnvironmentChoices mirrors lib/args.ts getEnvironmentChoices (without the
// server/local-key filters and without a limit set).
func (g Graph) EnvironmentChoices(userID, envParentID string) []EnvironmentChoice {
	choices := []EnvironmentChoice{}
	byParent := g.SubEnvironmentsByParentID()
	for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
		if !g.CanReadEnv(userID, env.ID) {
			continue
		}
		if env.IsSub {
			continue
		}
		parentLabel := g.EnvName(env.ID)
		choices = append(choices, EnvironmentChoice{Name: env.ID, Message: parentLabel})
		for _, sub := range byParent[env.ID] {
			if !g.CanReadEnv(userID, sub.ID) {
				continue
			}
			choices = append(choices, EnvironmentChoice{
				Name:    sub.ID,
				Message: "├── " + g.EnvName(sub.ID),
			})
		}
	}
	return choices
}

// AppsPassingEnvTest mirrors authz.getAppsPassingEnvTest with canUpdateEnv.
func (g Graph) AppsPassingEnvTest(userID string) []Obj {
	out := []Obj{}
	for _, app := range g.Apps() {
		for _, env := range g.EnvironmentsByEnvParentID()[app.ID] {
			if g.CanUpdateEnv(userID, env.ID) {
				out = append(out, app)
				break
			}
		}
	}
	return out
}

// normalizeFilePath mirrors lib/args.ts: expand a leading ~ only.
func NormalizeFilePath(path string) string {
	if strings.HasPrefix(path, "~") {
		if home, err := homeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}

// LocalKeys returns local keys in graphTypes order.
func (g Graph) LocalKeys() []Obj { return g.ordered("localKey") }

// Servers returns server keys in graphTypes order.
func (g Graph) Servers() []Obj { return g.ordered("server") }

// GeneratedEnvkeys returns generated envkeys in graphTypes order.
func (g Graph) GeneratedEnvkeys() []Obj { return g.ordered("generatedEnvkey") }

// License returns the org's license object.
func (g Graph) License() *Obj {
	for _, o := range g {
		if o.Type == "license" {
			copy := o
			return &copy
		}
	}
	return nil
}

// HasAllAppPermissions mirrors authz.hasAllAppPermissions for user accounts.
func (g Graph) HasAllAppPermissions(userID, appID string, permissions ...string) bool {
	role := g.AppRoleForUser(appID, userID)
	if role == nil {
		return false
	}
	perms := g.AppPermissions(role.ID)
	for _, p := range permissions {
		if !perms[p] {
			return false
		}
	}
	return true
}

// CanCreateServer mirrors authz.canCreateServer.
func (g Graph) CanCreateServer(userID, environmentID string) bool {
	env, ok := g[environmentID]
	if !ok || env.Type != TypeEnvironment {
		return false
	}
	app, ok := g[env.EnvParentID]
	if !ok || app.Type != TypeApp {
		return false
	}
	role, ok := g[env.EnvironmentRoleID]
	if !ok || !role.HasServers {
		return false
	}
	return g.EnvPermissions(userID, environmentID)["read"] &&
		g.HasAllAppPermissions(userID, app.ID, "app_manage_servers")
}

// CanCreateLocalKey mirrors authz.canCreateLocalKey.
func (g Graph) CanCreateLocalKey(userID, environmentID string) bool {
	env, ok := g[environmentID]
	if !ok || env.Type != TypeEnvironment {
		return false
	}
	app, ok := g[env.EnvParentID]
	if !ok || app.Type != TypeApp {
		return false
	}
	role, ok := g[env.EnvironmentRoleID]
	if !ok || !role.HasLocalKeys {
		return false
	}
	return g.EnvPermissions(userID, environmentID)["read"] &&
		g.HasAllAppPermissions(userID, app.ID, "app_manage_local_keys")
}

// CanCreateCliUserOrgRole mirrors authz.canCreateCliUser for a user account
// creating a cli user with no app grants.
func (g Graph) CanCreateCliUserOrgRole(userID, orgRoleID string) bool {
	user := g.OrgUser(userID)
	if user == nil || user.DeactivatedAt != 0 || user.DeletedAt != 0 {
		return false
	}
	currentRole, ok := g[user.OrgRoleID]
	if !ok || currentRole.Type != TypeOrgRole {
		return false
	}
	target, ok := g[orgRoleID]
	if !ok || target.Type != TypeOrgRole || !target.CanHaveCliUsers {
		return false
	}
	if !g.OrgPermissions(user.OrgRoleID)["org_manage_cli_users"] {
		return false
	}
	return currentRole.CanInviteAllOrgRoles || contains(currentRole.CanInviteOrgRoleIDs, target.ID)
}

// CliUserCreatableOrgRoles mirrors authz.getCliUserCreatableOrgRoles.
func (g Graph) CliUserCreatableOrgRoles(userID string) []Obj {
	out := []Obj{}
	for _, role := range g.OrgRoles() {
		if g.CanCreateCliUserOrgRole(userID, role.ID) {
			out = append(out, role)
		}
	}
	return out
}

// CliUsersSortedByName mirrors graphTypes' cliUsers (sorted by name).
func (g Graph) CliUsersSortedByName() []Obj {
	out := g.CliUsers()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// EnvParentPermissionsForAccess mirrors getEnvParentPermissions with
// accessParams (invite/device-grant key wrapping).
func (g Graph) EnvParentPermissionsForAccess(access AccessParams, envParentID string) map[string]bool {
	parent, ok := g[envParentID]
	if !ok {
		return map[string]bool{}
	}
	if parent.Type == TypeApp {
		if appRole := g.AppRoleForAccess(access, parent.ID); appRole != nil {
			return g.AppPermissions(appRole.ID)
		}
		return map[string]bool{}
	}
	if parent.Type == TypeBlock {
		var perms map[string]bool
		first := true
		for _, app := range g.ConnectedAppsForBlock(parent.ID) {
			appPerms := map[string]bool{}
			if appRole := g.AppRoleForAccess(access, app.ID); appRole != nil {
				appPerms = g.AppPermissions(appRole.ID)
			}
			if first {
				perms = appPerms
				first = false
				continue
			}
			for p := range perms {
				if !appPerms[p] {
					delete(perms, p)
				}
			}
		}
		if perms == nil {
			return map[string]bool{}
		}
		return perms
	}
	return map[string]bool{}
}

// CanReadLocalsVersions mirrors authz.canReadLocalsVersions.
func (g Graph) CanReadLocalsVersions(currentUserID, envParentID, localsUserID string) bool {
	if !g.userExists(currentUserID) {
		return false
	}
	parent, ok := g[envParentID]
	if !ok || (parent.Type != TypeApp && parent.Type != TypeBlock) {
		return false
	}
	// ensure the locals user can read their own locals
	if !g.CanReadLocals(localsUserID, envParentID, localsUserID) {
		return false
	}
	orgPerms := g.OrgPermissions(g.userOrgRoleID(currentUserID))
	if parent.Type == TypeBlock && orgPerms["blocks_read_all"] {
		return true
	}
	perms := g.EnvParentPermissions(envParentID, currentUserID)
	if currentUserID == localsUserID {
		return perms["app_read_own_locals"]
	}
	return perms["app_read_user_locals_history"]
}
