package coreproc

// Key distribution (task 7.3b): the Go port of
// core/src/lib/graph/current_encrypted_keys.ts + scoped.ts + the blob
// keySetDifference. Given a graph and an access scope, it computes which
// config parts every user device (and generated envkey / keyable parent) must
// hold. Grant actions diff the proposed graph against the current one and box-
// seal exactly the new entries; revocations produce an empty diff.
//
// This is validated against the TS oracle by
// scripts/parity/gen_keyset_fixtures.ts; see keyset_test.go.

// ScopeSet mirrors "all" | Set<string> | undefined in Rbac.OrgAccessScope.
type ScopeSet struct {
	Defined bool
	All     bool
	IDs     map[string]bool
}

func (s ScopeSet) has(id string) bool { return s.All || (s.IDs != nil && s.IDs[id]) }

// OrgAccessScope is Rbac.OrgAccessScope.
type OrgAccessScope struct {
	UserIDs          ScopeSet
	DeviceIDs        ScopeSet
	EnvParentIDs     ScopeSet
	EnvironmentIDs   ScopeSet
	KeyableParentIDs ScopeSet
}

type scopedGraph struct {
	users        []Obj
	apps         []Obj
	blocks       []Obj
	environments []Obj
	envkeys      []Obj
}

// GetScoped mirrors graph/scoped.ts.
func (g Graph) GetScoped(scope OrgAccessScope) scopedGraph {
	allUsers := append(append([]Obj{}, g.OrgUsers()...), g.CliUsers()...)
	out := scopedGraph{}

	if !scope.UserIDs.Defined && !scope.DeviceIDs.Defined && !scope.EnvParentIDs.Defined &&
		!scope.EnvironmentIDs.Defined && !scope.KeyableParentIDs.Defined {
		// scope == "all"
		out.users = allUsers
		out.apps = g.ordered(TypeApp)
		out.blocks = g.ordered(TypeBlock)
		out.environments = g.Environments()
		out.envkeys = g.ordered(TypeGeneratedEnvkey)
		return out
	}

	if scope.UserIDs.All {
		out.users = allUsers
	} else if scope.UserIDs.Defined {
		for _, u := range allUsers {
			if scope.UserIDs.has(u.ID) {
				out.users = append(out.users, u)
			}
		}
	}

	if (scope.UserIDs.All && scope.DeviceIDs.All) ||
		(!scope.UserIDs.Defined && scope.DeviceIDs.All) {
		// all devices, but scopeDevices is only consumed by callers that also
		// respect user/device filters; getCurrentEncryptedKeys does not use it.
	}

	if scope.EnvParentIDs.All {
		out.apps = g.ordered(TypeApp)
		out.blocks = g.ordered(TypeBlock)
	} else if scope.EnvParentIDs.Defined {
		for _, app := range g.ordered(TypeApp) {
			if scope.EnvParentIDs.has(app.ID) {
				out.apps = append(out.apps, app)
			}
		}
		for _, block := range g.ordered(TypeBlock) {
			if scope.EnvParentIDs.has(block.ID) {
				out.blocks = append(out.blocks, block)
			}
		}
	}

	if (scope.EnvParentIDs.All && scope.EnvironmentIDs.All) ||
		(!scope.EnvParentIDs.Defined && scope.EnvironmentIDs.All) {
		out.environments = g.Environments()
	} else if scope.EnvParentIDs.Defined || scope.EnvironmentIDs.Defined {
		for _, env := range g.Environments() {
			if (!scope.EnvParentIDs.Defined || scope.EnvParentIDs.has(env.EnvParentID)) &&
				(!scope.EnvironmentIDs.Defined || scope.EnvironmentIDs.has(env.ID)) {
				out.environments = append(out.environments, env)
			}
		}
	}

	if (scope.EnvParentIDs.All && scope.EnvironmentIDs.All && scope.KeyableParentIDs.All) ||
		(!scope.EnvParentIDs.Defined && scope.EnvironmentIDs.All && scope.KeyableParentIDs.All) ||
		(!scope.EnvParentIDs.Defined && !scope.EnvironmentIDs.Defined && scope.KeyableParentIDs.All) ||
		(!scope.EnvParentIDs.Defined && !scope.EnvironmentIDs.Defined && !scope.KeyableParentIDs.Defined) {
		out.envkeys = g.ordered(TypeGeneratedEnvkey)
	} else if scope.KeyableParentIDs.Defined {
		for _, ge := range g.ordered(TypeGeneratedEnvkey) {
			if (!scope.EnvParentIDs.Defined || scope.EnvParentIDs.has(ge.AppID)) &&
				(!scope.EnvironmentIDs.Defined || scope.EnvironmentIDs.has(ge.EnvironmentID)) &&
				(!scope.KeyableParentIDs.Defined || scope.KeyableParentIDs.has(ge.KeyableParentID)) {
				out.envkeys = append(out.envkeys, ge)
			}
		}
	}
	return out
}

// DeviceIDsForUser mirrors getDeviceIdsForUser: active devices, invites,
// device grants, and the active recovery key. A cliUser maps to ["cli"].
func (g Graph) DeviceIDsForUser(userID string, now int64) []string {
	if cli := g.FindCliUser(userID); cli != nil {
		if cli.DeactivatedAt != 0 {
			return nil
		}
		return []string{"cli"}
	}
	var ids []string
	for _, d := range g.ordered(TypeOrgUserDevice) {
		if d.UserID == userID && d.DeactivatedAt == 0 {
			ids = append(ids, d.ID)
		}
	}
	for _, inv := range g.ordered(TypeInvite) {
		if inv.InviteeID == userID && inv.AcceptedAt == 0 && inv.ExpiresAt > now {
			ids = append(ids, inv.ID)
		}
	}
	for _, grant := range g.ordered(TypeDeviceGrant) {
		if grant.GranteeID == userID && grant.AcceptedAt == 0 && grant.ExpiresAt > now {
			ids = append(ids, grant.ID)
		}
	}
	for _, rk := range g.ordered(TypeRecoveryKey) {
		if rk.UserID == userID && rk.RedeemedAt == 0 {
			ids = append(ids, rk.ID)
		}
	}
	return ids
}

// SetPath writes value at path, creating intermediate maps (lodash.set).
func SetPath(root map[string]any, path []string, value any) {
	current := root
	for i, key := range path {
		if i == len(path)-1 {
			current[key] = value
			return
		}
		next, ok := current[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
}

// CurrentEncryptedKeys mirrors getCurrentEncryptedKeys(graph, scope, now,
// skipFilterActive=true). The result is the JSON-shaped key set; the caller
// diffs it against a proposed graph.
func (g Graph) CurrentEncryptedKeys(scope OrgAccessScope, now int64, skipFilterActive bool) map[string]any {
	active := g
	if !skipFilterActive {
		active = g.ActiveGraph()
	}
	scoped := active.GetScoped(scope)
	allUsers := append(append([]Obj{}, active.OrgUsers()...), active.CliUsers()...)

	scopeUsers := make([]Obj, 0, len(scoped.users))
	for _, u := range scoped.users {
		if u.DeactivatedAt == 0 {
			scopeUsers = append(scopeUsers, u)
		}
	}

	keys := map[string]any{"type": "keySet"}
	deviceIDsByUser := map[string][]string{}

	addUserPath := func(userID string, path []string, value any) {
		deviceIDs, ok := deviceIDsByUser[userID]
		if !ok {
			deviceIDs = active.DeviceIDsForUser(userID, now)
			if scope.DeviceIDs.Defined && !scope.DeviceIDs.All {
				filtered := make([]string, 0, len(deviceIDs))
				for _, id := range deviceIDs {
					if scope.DeviceIDs.has(id) {
						filtered = append(filtered, id)
					}
				}
				deviceIDs = filtered
			}
			deviceIDsByUser[userID] = deviceIDs
		}
		for _, deviceID := range deviceIDs {
			full := append([]string{"users", userID, deviceID}, path...)
			SetPath(keys, full, value)
		}
	}

	siblingsFor := func(env Obj) []string {
		var ids []string
		for _, sibling := range active.EnvironmentsByEnvParentID()[env.EnvParentID] {
			if sibling.ID == env.ID || sibling.IsSub || sibling.EnvUpdatedAt == 0 {
				continue
			}
			if env.IsSub && env.ParentEnvironmentID == sibling.ID {
				continue
			}
			ids = append(ids, sibling.ID)
		}
		return ids
	}

	for _, user := range scopeUsers {
		for _, env := range scoped.environments {
			if env.EnvUpdatedAt == 0 {
				continue
			}
			addEnvironmentPath := func(part string, value any) {
				addUserPath(user.ID, []string{env.EnvParentID, "environments", env.ID, part}, value)
			}
			permissions := active.EnvPermissions(user.ID, env.ID)
			if permissions["read"] {
				addEnvironmentPath("env", true)
				if siblings := siblingsFor(env); len(siblings) > 0 {
					addEnvironmentPath("inheritanceOverrides", stringSliceAny(siblings))
				}
			}
			if permissions["read_meta"] {
				addEnvironmentPath("meta", true)
			}
			if permissions["read_inherits"] {
				addEnvironmentPath("inherits", true)
			}
			if permissions["read_history"] {
				addEnvironmentPath("changesets", true)
			}
		}
	}

	for _, ge := range scoped.envkeys {
		keyableParent, ok := active[ge.KeyableParentID]
		if !ok {
			continue
		}
		environment, ok := active[keyableParent.EnvironmentID]
		if !ok {
			continue
		}

		var props []string
		if environment.IsSub {
			if parent, ok := active[environment.ParentEnvironmentID]; ok && parent.EnvUpdatedAt != 0 {
				props = append(props, "env")
			}
			if environment.EnvUpdatedAt != 0 {
				props = append(props, "subEnv")
			}
		} else if environment.EnvUpdatedAt != 0 {
			props = append(props, "env")
		}

		if keyableParent.Type == TypeLocalKey {
			if app, ok := active[keyableParent.AppID]; ok && app.LocalsUpdatedAtByUser[keyableParent.UserID] != 0 {
				props = append(props, "localOverrides")
			}
		}

		for _, prop := range props {
			SetPath(keys, []string{"keyableParents", keyableParent.ID, ge.ID, prop}, true)
		}

		if siblings := siblingsFor(environment); len(siblings) > 0 {
			include := environment.EnvUpdatedAt != 0
			if environment.IsSub {
				if parent, ok := active[environment.ParentEnvironmentID]; ok {
					include = parent.EnvUpdatedAt != 0 || environment.EnvUpdatedAt != 0
				}
			}
			if include {
				SetPath(keys, []string{"keyableParents", keyableParent.ID, ge.ID, "inheritanceOverrides"}, stringSliceAny(siblings))
			}
		}

		for _, block := range active.ConnectedBlocksForApp(keyableParent.AppID) {
			if scope.EnvParentIDs.Defined && !scope.EnvParentIDs.All && !scope.EnvParentIDs.has(block.ID) {
				continue
			}
			blockEnvs := active.ConnectedBlockEnvironmentsForApp(keyableParent.AppID, block.ID, keyableParent.EnvironmentID, "")
			if len(blockEnvs) == 0 {
				continue
			}
			blockEnv := blockEnvs[0]

			var blockProps []string
			if blockEnv.IsSub {
				if parent, ok := active[blockEnv.ParentEnvironmentID]; ok && parent.EnvUpdatedAt != 0 {
					blockProps = append(blockProps, "env")
				}
				if blockEnv.EnvUpdatedAt != 0 {
					blockProps = append(blockProps, "subEnv")
				}
			} else if blockEnv.EnvUpdatedAt != 0 {
				blockProps = append(blockProps, "env")
			}
			if keyableParent.Type == TypeLocalKey && block.LocalsUpdatedAtByUser[keyableParent.UserID] != 0 {
				blockProps = append(blockProps, "localOverrides")
			}
			for _, prop := range blockProps {
				SetPath(keys, []string{"blockKeyableParents", block.ID, keyableParent.ID, ge.ID, prop}, true)
			}

			if siblings := siblingsFor(blockEnv); len(siblings) > 0 {
				include := blockEnv.EnvUpdatedAt != 0
				if blockEnv.IsSub {
					if parent, ok := active[blockEnv.ParentEnvironmentID]; ok {
						include = parent.EnvUpdatedAt != 0 || blockEnv.EnvUpdatedAt != 0
					}
				}
				if include {
					SetPath(keys, []string{"blockKeyableParents", block.ID, keyableParent.ID, ge.ID, "inheritanceOverrides"}, stringSliceAny(siblings))
				}
			}
		}
	}

	for _, envParent := range append(append([]Obj{}, scoped.apps...), scoped.blocks...) {
		if len(envParent.LocalsUpdatedAtByUser) == 0 {
			continue
		}
		maybeAddLocals := func(userID, localsUserID string) {
			user, ok := active[userID]
			if !ok {
				return
			}
			orgPermissions := active.OrgPermissions(user.OrgRoleID)
			if envParent.Type == TypeBlock && orgPermissions["blocks_read_all"] {
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "env"}, true)
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "meta"}, true)
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "changesets"}, true)
				return
			}
			parentPermissions := active.EnvParentPermissions(envParent.ID, userID)
			if parentPermissions["app_read_user_locals"] ||
				(userID == localsUserID && parentPermissions["app_read_own_locals"]) {
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "env"}, true)
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "meta"}, true)
				addUserPath(userID, []string{envParent.ID, "locals", localsUserID, "changesets"}, true)
			}
		}

		for _, localsUser := range scopeUsers {
			if envParent.LocalsUpdatedAtByUser[localsUser.ID] == 0 {
				continue
			}
			for _, user := range allUsers {
				maybeAddLocals(user.ID, localsUser.ID)
			}
		}

		if scope.UserIDs.Defined && !scope.UserIDs.All {
			for _, localsUser := range allUsers {
				if envParent.LocalsUpdatedAtByUser[localsUser.ID] == 0 {
					continue
				}
				for _, user := range scopeUsers {
					maybeAddLocals(user.ID, localsUser.ID)
				}
			}
		}
	}

	return keys
}

func stringSliceAny(in []string) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

// KeySetDifference mirrors blob.keySetDifference → objectDifference(set1,
// set2): every scalar leaf of set1 whose path does not exist in set2.
func KeySetDifference(a, b map[string]any) map[string]any {
	pathsA := objectPaths(a, nil)
	pathsB := map[string]bool{}
	for _, path := range objectPaths(b, nil) {
		pathsB[pathKey(path)] = true
	}
	out := map[string]any{}
	for _, path := range pathsA {
		if pathsB[pathKey(path)] {
			continue
		}
		SetPath(out, path, pathValue(a, path))
	}
	out["type"] = "keySet"
	return out
}

func pathKey(path []string) string {
	out := ""
	for i, p := range path {
		if i > 0 {
			out += "\x00"
		}
		out += p
	}
	return out
}

// objectPaths mirrors objectPaths: scalar leaves, arrays treated as leaves,
// "type" keys skipped at every level.
func objectPaths(obj map[string]any, prefix []string) [][]string {
	var paths [][]string
	for key, value := range obj {
		if key == "type" {
			continue
		}
		path := append(append([]string{}, prefix...), key)
		if nested, ok := value.(map[string]any); ok {
			paths = append(paths, objectPaths(nested, path)...)
		} else {
			paths = append(paths, path)
		}
	}
	return paths
}

func pathValue(obj map[string]any, path []string) any {
	var current any = obj
	for _, key := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = m[key]
	}
	return current
}

// RequiredEnvsForKeySet mirrors requiredEnvsForKeySet: the env parents whose
// plaintext config keys must be fetched before wrapping, and those whose
// changeset keys are needed.
func RequiredEnvsForKeySet(graph Graph, keySet map[string]any) (envs, changesets map[string]bool) {
	envs = map[string]bool{}
	changesets = map[string]bool{}

	for _, devicesRaw := range asAnyMap(keySet["users"]) {
		for _, parentsRaw := range asAnyMap(devicesRaw) {
			for envParentID, parentRaw := range asAnyMap(parentsRaw) {
				parent := asAnyMap(parentRaw)
				for _, envRaw := range asAnyMap(parent["environments"]) {
					parts := asAnyMap(envRaw)
					if parts["env"] != nil || parts["meta"] != nil || parts["inherits"] != nil {
						envs[envParentID] = true
					}
					if parts["changesets"] != nil {
						changesets[envParentID] = true
					}
				}
				if parent["locals"] != nil {
					envs[envParentID] = true
				}
			}
		}
	}
	for blockID := range asAnyMap(keySet["blockKeyableParents"]) {
		envs[blockID] = true
	}
	for keyableParentID := range asAnyMap(keySet["keyableParents"]) {
		if keyableParent, ok := graph[keyableParentID]; ok {
			envs[keyableParent.AppID] = true
		}
	}
	return envs, changesets
}

func asAnyMap(value any) map[string]any {
	m, _ := value.(map[string]any)
	return m
}
