package server

// Inheritance override distribution (core_process/src/lib/envs/encrypted_keys.ts
// addUserInheritanceOverrides/addKeyableParentInheritanceOverrides).
//
// An inheriting variable stores only {inheritsEnvironmentId}. The value readers
// consume lives in an inheritanceOverrides part sealed under its own key,
// <inheritingEnvId>||env||<baseEnvId>. The parts written here are:
//   - resolve: snapshot of the base environment's cells, following chains the
//     same way sdks/envkey-source/parser does;
//   - key: minted when missing, stored in account state so later commits reuse it;
//   - recipients: every active device of a user who can read the inheriting
//     environment, and every active local/server envkey on it.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

// inheritanceSnapshot is the resolved override part for one base environment.
type inheritanceSnapshot struct {
	BaseID  string
	Cells   map[string]any
	Omitted []string
}

// inheritanceReport is the dry-run / repair output for one inheriting env.
type inheritanceReport struct {
	EnvironmentID   string                         `json:"environmentId"`
	EnvironmentName string                         `json:"environmentName"`
	BaseEnvironment map[string]inheritanceBaseInfo `json:"baseEnvironments"`
}

type inheritanceBaseInfo struct {
	Name     string            `json:"name"`
	KeyState string            `json:"keyState"` // existing | missing
	Resolved []string          `json:"resolved"`
	Omitted  []string          `json:"omitted"`
	Kinds    map[string]string `json:"kinds"`
	Chained  bool              `json:"chained"`
}

// committedVariables returns the committed variables of an environment, with
// the meta overlay applied (the same view envBase gives commitEnvs).
func (s *stateStore) variablesForCommit(accountID, envID string, envStates map[string]map[string]any) (map[string]any, error) {
	if envStates != nil {
		if vars := envStates[envID]; vars != nil {
			return vars, nil
		}
	}
	return s.committedVariables(accountID, envID)
}

func (s *stateStore) committedVariables(accountID, envID string) (map[string]any, error) {
	envWithMeta, err := s.envBase(accountID, envID)
	if err != nil {
		return nil, err
	}
	return asMap(envWithMeta["variables"]), nil
}

// inheritedBaseIDs validates and returns the base environment ids referenced by
// the committed cells of envID.
func (s *stateStore) inheritedBaseIDs(accountID, envID string, envStates map[string]map[string]any) ([]string, error) {
	vars, err := s.variablesForCommit(accountID, envID, envStates)
	if err != nil {
		return nil, err
	}
	return s.validateInheritedReferences(accountID, envID, vars)
}

// validateInheritedReferences returns the validated base ids referenced by vars.
func (s *stateStore) validateInheritedReferences(accountID, envID string, vars map[string]any) ([]string, error) {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil || asString(env["type"]) != "environment" {
		return nil, fmt.Errorf("environment %s not found", envID)
	}

	ids := map[string]bool{}
	for _, raw := range vars {
		if id := asString(asMap(raw)["inheritsEnvironmentId"]); id != "" {
			ids[id] = true
		}
	}

	out := make([]string, 0, len(ids))
	for id := range ids {
		base := asMap(graph[id])
		if base == nil || asString(base["type"]) != "environment" {
			return nil, fmt.Errorf("inherited environment %s not found", id)
		}
		if truthy(base["isSub"]) {
			return nil, fmt.Errorf("inherited environment %s (%s) is a branch; branches cannot be inherited from", id, asString(base["name"]))
		}
		if asString(base["envParentId"]) != asString(env["envParentId"]) {
			return nil, fmt.Errorf("inherited environment %s is not a sibling of %s", id, envID)
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

// overrideSnapshots resolves the override part for every base in the chain of
// envID's inherited cells. Cells stay as keyable cells (they may themselves
// carry inheritsEnvironmentId for chained inheritance), matching the parser.
func (s *stateStore) overrideSnapshots(accountID, envID string, envStates map[string]map[string]any) (map[string]*inheritanceSnapshot, error) {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil || asString(env["type"]) != "environment" {
		return nil, fmt.Errorf("environment %s not found", envID)
	}
	vars, err := s.variablesForCommit(accountID, envID, envStates)
	if err != nil {
		return nil, err
	}
	if _, err := s.validateInheritedReferences(accountID, envID, vars); err != nil {
		return nil, err
	}
	isSub := truthy(env["isSub"])

	out := map[string]*inheritanceSnapshot{}
	get := func(baseID string) *inheritanceSnapshot {
		if snap := out[baseID]; snap != nil {
			return snap
		}
		snap := &inheritanceSnapshot{BaseID: baseID, Cells: map[string]any{}}
		out[baseID] = snap
		return snap
	}

	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		current := asString(asMap(vars[key])["inheritsEnvironmentId"])
		visited := map[string]bool{}
		for current != "" {
			if visited[current] {
				return nil, fmt.Errorf("circular inheritance while resolving %s", key)
			}
			visited[current] = true

			cell, err := s.inheritedCell(accountID, envID, current, key, isSub, envStates)
			if err != nil {
				return nil, err
			}
			snap := get(current)
			if cell == nil {
				snap.Omitted = append(snap.Omitted, key)
				break
			}
			snap.Cells[key] = cell
			current = asString(cell["inheritsEnvironmentId"])
			if current == "" {
				break
			}
		}
	}
	return out, nil
}

// inheritedCell is the base environment's cell for key, falling back to the
// already committed override when the base cell is empty (TS getInheritanceOverrides).
func (s *stateStore) inheritedCell(accountID, envID, baseID, key string, inheritingIsSub bool, envStates map[string]map[string]any) (map[string]any, error) {
	vars, err := s.variablesForCommit(accountID, baseID, envStates)
	if err != nil {
		return nil, err
	}
	cell := asMap(vars[key])
	if cell == nil || len(cell) == 0 {
		if entry := s.envEntry(accountID, configComposite(envID, "env", baseID)); entry != nil {
			cell = asMap(asMap(entry["env"])[key])
		}
	}
	if (cell == nil || len(cell) == 0) && inheritingIsSub {
		return map[string]any{"isUndefined": true}, nil
	}
	if cell == nil || len(cell) == 0 {
		return nil, nil
	}
	return cell, nil
}

// ensureOverrideKey returns the existing override key for (envID, baseID) or
// mints one and stores it with the snapshot in account state.
func (s *stateStore) ensureOverrideKey(accountID, envID, baseID string, cells map[string]any) (string, error) {
	composite := configComposite(envID, "env", baseID)
	if key := s.configKey(accountID, composite); key != "" {
		return key, nil
	}
	key, err := crypto.GenerateSymmetricKey()
	if err != nil {
		return "", err
	}
	acct := s.accountStates[accountID]
	envs := asMap(acct["envs"])
	if envs == nil {
		envs = map[string]any{}
		acct["envs"] = envs
	}
	envs[composite] = map[string]any{"key": key, "env": cells}
	return key, nil
}

// sealOverrideSnapshot seals the resolved cells for one base environment.
func sealOverrideSnapshot(cells map[string]any, key string) (sealedPart, error) {
	raw, err := json.Marshal(cells)
	if err != nil {
		return nil, err
	}
	return sealSymmetricPart(raw, key)
}

// activeGeneratedEnvkey returns the generated envkey currently attached to a
// keyable parent, mirroring getActiveGeneratedEnvkeysByKeyableParentId.
func (s *stateStore) activeGeneratedEnvkey(accountID, keyableParentID string) map[string]any {
	for _, raw := range s.graph(accountID) {
		obj := asMap(raw)
		if obj == nil || asString(obj["type"]) != "generatedEnvkey" {
			continue
		}
		if asString(obj["keyableParentId"]) == keyableParentID && !jsTruthy(obj["deletedAt"]) {
			return obj
		}
	}
	return nil
}

type keyableTarget struct {
	path []string
	obj  map[string]any
}

// inheritingKeyables lists the local/server keys on envID (and on its connected
// block environments for an app env) with the keys path their envkey rows use.
func (s *stateStore) inheritingKeyables(accountID, envID string) []keyableTarget {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil {
		return nil
	}
	graphTyped, err := graphForAuthz(graph)
	if err != nil {
		return nil
	}

	var targets []keyableTarget
	add := func(kps []any, base []string) {
		for _, raw := range kps {
			kp := asMap(raw)
			if kp == nil {
				continue
			}
			targets = append(targets, keyableTarget{path: base, obj: kp})
		}
	}

	add(s.localKeysFor(accountID, envID), []string{"keyableParents"})
	add(s.serversFor(accountID, envID), []string{"keyableParents"})

	if asString(env["envParentId"]) != "" && asString(asMap(graph[asString(env["envParentId"])])["type"]) == "app" {
		for _, blockEnv := range graphTyped.ConnectedBlockEnvironmentsForApp(
			asString(env["envParentId"]), "", "", asString(env["environmentRoleId"])) {
			base := []string{"blockKeyableParents", blockEnv.EnvParentID}
			add(s.localKeysFor(accountID, blockEnv.ID), base)
			add(s.serversFor(accountID, blockEnv.ID), base)
		}
	}
	return targets
}

// inheritanceCompositeID is environmentCompositeId for the cli coreproc graph.
func inheritanceCompositeID(env coreproc.Obj) string {
	composite := env.EnvironmentRoleID
	if env.IsSub {
		composite += "|" + strings.ToLower(env.SubName)
	}
	return composite
}

// overrideKeyables lists the envkeys that inherit through envID. For an app
// environment these are local/server keys on it and its branches; for a block
// environment they are keys on the connected app environments that share its
// composite (plus their branches), addressed through blockKeyableParents.
func (s *stateStore) overrideKeyables(accountID, envID string) []keyableTarget {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil {
		return nil
	}
	graphTyped, err := graphForAuthz(graph)
	if err != nil {
		return nil
	}
	envObj, ok := graphTyped[envID]
	if !ok {
		return nil
	}
	parentType := asString(asMap(graph[asString(env["envParentId"])])["type"])

	var targets []keyableTarget
	addID := func(id string, base []string) {
		for _, raw := range append(s.localKeysFor(accountID, id), s.serversFor(accountID, id)...) {
			kp := asMap(raw)
			if kp != nil {
				targets = append(targets, keyableTarget{path: base, obj: kp})
			}
		}
	}
	subIDs := func(id string) []string {
		var out []string
		for _, sub := range graphTyped.EnvironmentsByEnvParentID()[id] {
			if sub.IsSub {
				out = append(out, sub.ID)
			}
		}
		return out
	}

	if parentType == "block" {
		blockID := asString(env["envParentId"])
		base := []string{"blockKeyableParents", blockID}
		addID(envID, base)
		for _, id := range subIDs(envID) {
			addID(id, base)
		}
		composite := inheritanceCompositeID(envObj)
		for _, app := range graphTyped.ConnectedAppsForBlock(blockID) {
			for _, appEnv := range graphTyped.EnvironmentsByEnvParentID()[app.ID] {
				if inheritanceCompositeID(appEnv) != composite {
					continue
				}
				addID(appEnv.ID, base)
				for _, id := range subIDs(appEnv.ID) {
					addID(id, base)
				}
			}
		}
		return targets
	}

	base := []string{"keyableParents"}
	addID(envID, base)
	return targets
}

// wrapOverrideKey encrypts an override key for every permitted user device and
// every active envkey on the inheriting environment. It returns true when any
// keyable-parent entry was added (the caller must sign a trust chain).
func (s *stateStore) wrapOverrideKey(accountID string, keys map[string]any, inheritingEnvID, baseID, key string, privkey *crypto.Privkey) (bool, error) {
	if key == "" {
		return false, fmt.Errorf("missing inheritance override key for %s||env||%s", inheritingEnvID, baseID)
	}
	graphTyped, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return false, err
	}
	currentUserID := asString(s.lookupAuth(accountID)["userId"])
	if currentUserID != "" && !graphTyped.EnvPermissions(currentUserID, baseID)["read"] {
		return false, fmt.Errorf("no read permission on inherited environment %s", baseID)
	}
	now := nowMillis()
	env := asMap(s.graph(accountID)[inheritingEnvID])
	envParentID := asString(env["envParentId"])

	allUsers := append(append([]coreproc.Obj{}, graphTyped.OrgUsers()...), graphTyped.CliUsers()...)
	for _, user := range allUsers {
		if !graphTyped.EnvPermissions(user.ID, inheritingEnvID)["read"] {
			continue
		}
		for _, device := range s.devicePubkeysForUser(accountID, user.ID, now) {
			path := []string{"users", user.ID, device.ID, envParentID, "environments", inheritingEnvID, "inheritanceOverrides", baseID}
			if err := wrapConfigKey(keys, path, key, device.Pubkey, privkey, true); err != nil {
				return false, err
			}
		}
	}

	hasKeyable := false
	for _, target := range s.overrideKeyables(accountID, inheritingEnvID) {
		envkey := s.activeGeneratedEnvkey(accountID, asString(target.obj["id"]))
		if envkey == nil {
			continue
		}
		// keyableParents rows carry a {data: EncryptedData} wrapper.
		path := append(append([]string{}, target.path...), asString(target.obj["id"]), asString(envkey["id"]), "inheritanceOverrides", baseID, "data")
		if err := wrapConfigKey(keys, path, key, envkey["pubkey"], privkey, true); err != nil {
			return false, err
		}
		if envkey["pubkey"] != nil {
			hasKeyable = true
		}
	}
	return hasKeyable, nil
}

// signEnvsTrustChain signs the operator's trust chain for an UPDATE_ENVS payload
// that carries keyable-parent keys.
func (s *stateStore) signEnvsTrustChain(accountID string) (map[string]any, error) {
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return nil, err
	}
	auth := s.lookupAuth(accountID)
	authID := asString(auth["deviceId"])
	if authID == "" {
		authID = asString(auth["userId"])
	}
	chain, err := s.userTrustChain(accountID, authID)
	if err != nil {
		return nil, err
	}
	signed, err := crypto.SignUpdateEnvsTrustChain(chain, privkey)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": signed.Data}, nil
}

// inheritanceReportFor builds the dry-run report for an inheriting environment.
func (s *stateStore) inheritanceReportFor(accountID, envID string) (*inheritanceReport, error) {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil || asString(env["type"]) != "environment" {
		return nil, fmt.Errorf("environment %s not found", envID)
	}
	graphTyped, _ := graphForAuthz(graph)
	envName := asString(env["name"])
	if graphTyped != nil {
		envName = graphTyped.EnvName(envID)
	}
	bases, err := s.inheritedBaseIDs(accountID, envID, nil)
	if err != nil {
		return nil, err
	}
	if len(bases) == 0 {
		return nil, fmt.Errorf("%s (%s) has no inherited variables", envName, envID)
	}
	snapshots, err := s.overrideSnapshots(accountID, envID, nil)
	if err != nil {
		return nil, err
	}
	report := &inheritanceReport{
		EnvironmentID:   envID,
		EnvironmentName: envName,
		BaseEnvironment: map[string]inheritanceBaseInfo{},
	}
	for _, baseID := range bases {
		snap := snapshots[baseID]
		baseName := asString(asMap(graph[baseID])["name"])
		if graphTyped != nil {
			baseName = graphTyped.EnvName(baseID)
		}
		info := inheritanceBaseInfo{
			Name:     baseName,
			KeyState: "missing",
		}
		if s.configKey(accountID, configComposite(envID, "env", baseID)) != "" {
			info.KeyState = "existing"
		}
		if snap != nil {
			info.Kinds = map[string]string{}
			for key, rawCell := range snap.Cells {
				cell := asMap(rawCell)
				info.Resolved = append(info.Resolved, key)
				switch {
				case asString(cell["inheritsEnvironmentId"]) != "":
					info.Kinds[key] = "chained"
					info.Chained = true
				case truthy(cell["isUndefined"]):
					info.Kinds[key] = "undefined"
				case truthy(cell["isEmpty"]):
					info.Kinds[key] = "empty"
				default:
					info.Kinds[key] = "value"
				}
			}
			info.Omitted = append(info.Omitted, snap.Omitted...)
		}
		sort.Strings(info.Resolved)
		sort.Strings(info.Omitted)
		report.BaseEnvironment[baseID] = info
	}
	return report, nil
}

// distributeEnvPartKeys wraps the env/meta/inherits/changeset keys of every
// committed environment for permitted users and active envkeys, mirroring the
// non-init branch of encryptedKeyParamsForEnvironments. It returns true when a
// keyable-parent entry was added.
func (s *stateStore) distributeEnvPartKeys(accountID string, envIDs []string, keys map[string]any, privkey *crypto.Privkey) (bool, error) {
	graphTyped, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return false, err
	}
	now := nowMillis()
	hasKeyable := false
	currentUserID := asString(s.lookupAuth(accountID)["userId"])
	if currentUserID == "" {
		currentUserID = asString(s.lookupAuth(accountID)["deviceId"])
	}

	wrap := func(path []string, key string, pubkeyRaw any) error {
		// Optimized empty environments intentionally have no key.
		return wrapConfigKey(keys, path, key, pubkeyRaw, privkey, false)
	}

	allUsers := append(append([]coreproc.Obj{}, graphTyped.OrgUsers()...), graphTyped.CliUsers()...)
	for _, envID := range envIDs {
		env := asMap(s.graph(accountID)[envID])
		if env == nil || asString(env["type"]) != "environment" {
			continue
		}
		envParentID := asString(env["envParentId"])
		envKey := s.configKey(accountID, configComposite(envID, "env", ""))
		metaKey := s.configKey(accountID, configComposite(envID, "meta", ""))
		inheritsKey := s.configKey(accountID, configComposite(envID, "inherits", ""))
		changesetKey := s.changesetKey(accountID, envID)
		// TS envParamsForEnvironments runs with newKeysOnly on normal commits:
		// existing env part keys are reused, so their shares are not resent.
		envNew := envKey == ""
		metaNew := metaKey == ""
		inheritsNew := inheritsKey == ""

		for _, user := range allUsers {
			perms := graphTyped.EnvPermissions(user.ID, envID)
			currentPerms := graphTyped.EnvPermissions(currentUserID, envID)
			for _, device := range s.devicePubkeysForUser(accountID, user.ID, now) {
				base := []string{"users", user.ID, device.ID, envParentID, "environments", envID}
				if perms["read"] && currentPerms["read"] && envNew {
					if err := wrap(append(append([]string{}, base...), "env"), envKey, device.Pubkey); err != nil {
						return false, err
					}
				}
				if perms["read_meta"] && currentPerms["read_meta"] && metaNew {
					if err := wrap(append(append([]string{}, base...), "meta"), metaKey, device.Pubkey); err != nil {
						return false, err
					}
				}
				if perms["read_inherits"] && currentPerms["read_inherits"] && inheritsNew {
					if err := wrap(append(append([]string{}, base...), "inherits"), inheritsKey, device.Pubkey); err != nil {
						return false, err
					}
				}
				if perms["read"] && perms["read_history"] && currentPerms["read"] && currentPerms["read_history"] && changesetKey != "" {
					if err := wrap(append(append([]string{}, base...), "changesets"), changesetKey, device.Pubkey); err != nil {
						return false, err
					}
				}
			}
		}

		parentKey := ""
		parentNew := false
		if truthy(env["isSub"]) {
			parentKey = s.configKey(accountID, configComposite(asString(env["parentEnvironmentId"]), "env", ""))
			parentNew = parentKey == ""
		}
		for _, target := range s.inheritingKeyables(accountID, envID) {
			envkey := s.activeGeneratedEnvkey(accountID, asString(target.obj["id"]))
			if envkey == nil {
				continue
			}
			path := append(append([]string{}, target.path...), asString(target.obj["id"]), asString(envkey["id"]))
			if truthy(env["isSub"]) {
				if envNew {
					if err := wrap(append(append([]string{}, path...), "subEnv", "data"), envKey, envkey["pubkey"]); err != nil {
						return false, err
					}
				}
				if parentNew {
					if err := wrap(append(append([]string{}, path...), "env", "data"), parentKey, envkey["pubkey"]); err != nil {
						return false, err
					}
				}
				hasKeyable = hasKeyable || (envNew && envKey != "") || (parentNew && parentKey != "")
			} else if envNew && envKey != "" {
				if err := wrap(append(append([]string{}, path...), "env", "data"), envKey, envkey["pubkey"]); err != nil {
					return false, err
				}
				hasKeyable = true
			}
		}
	}
	return hasKeyable, nil
}

// distributeLocalsPartKeys wraps the env/meta/changeset keys of committed
// locals ("app|user") for permitted users, and the locals env key for the
// user's local/server envkeys as localOverrides.
func (s *stateStore) distributeLocalsPartKeys(accountID string, envIDs []string, envsAfter, keys map[string]any, privkey *crypto.Privkey) (bool, error) {
	graphTyped, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return false, err
	}
	now := nowMillis()
	hasKeyable := false

	wrap := func(path []string, key string, pubkeyRaw any) error {
		// locals keys are created by initEnvs; skip when this commit does not
		// have them yet instead of failing the init path.
		return wrapConfigKey(keys, path, key, pubkeyRaw, privkey, false)
	}

	for _, envID := range envIDs {
		if env := asMap(s.graph(accountID)[envID]); env != nil && asString(env["type"]) == "environment" {
			continue
		}
		parts := split2(envID, "|")
		envParentID, localsUserID := parts[0], parts[1]
		if envParentID == "" || localsUserID == "" {
			continue
		}
		envParent := asMap(s.graph(accountID)[envParentID])
		if envParent == nil {
			continue
		}
		envKey := s.configKey(accountID, configComposite(envID, "env", ""))
		envNew := envKey == ""
		if envKey == "" {
			envKey = asString(asMap(envsAfter[configComposite(envID, "env", "")])["key"])
		}
		metaKey := s.configKey(accountID, configComposite(envID, "meta", ""))
		metaNew := metaKey == ""
		if metaKey == "" {
			metaKey = asString(asMap(envsAfter[configComposite(envID, "meta", "")])["key"])
		}
		changesetKey := s.changesetKey(accountID, envID)

		allUsers := append(append([]coreproc.Obj{}, graphTyped.OrgUsers()...), graphTyped.CliUsers()...)
		for _, user := range allUsers {
			if !graphTyped.CanReadLocals(user.ID, envParentID, localsUserID) {
				continue
			}
			for _, device := range s.devicePubkeysForUser(accountID, user.ID, now) {
				base := []string{"users", user.ID, device.ID, envParentID, "locals", localsUserID}
				if envNew {
					if err := wrap(append(append([]string{}, base...), "env"), envKey, device.Pubkey); err != nil {
						return false, err
					}
				}
				if metaNew {
					if err := wrap(append(append([]string{}, base...), "meta"), metaKey, device.Pubkey); err != nil {
						return false, err
					}
				}
				if changesetKey != "" && graphTyped.CanReadLocalsVersions(user.ID, envParentID, localsUserID) {
					if err := wrap(append(append([]string{}, base...), "changesets"), changesetKey, device.Pubkey); err != nil {
						return false, err
					}
				}
			}
		}

		connectedApps := map[string]bool{}
		if asString(envParent["type"]) == "block" {
			for _, app := range graphTyped.ConnectedAppsForBlock(envParentID) {
				connectedApps[app.ID] = true
			}
		}
		for _, kp := range graphTyped.LocalKeys() {
			if kp.UserID != localsUserID || kp.DeletedAt != 0 {
				continue
			}
			kpEnv, ok := graphTyped[kp.EnvironmentID]
			if !ok {
				continue
			}
			var base []string
			if asString(envParent["type"]) == "block" {
				if !connectedApps[kpEnv.EnvParentID] {
					continue
				}
				base = []string{"blockKeyableParents", envParentID}
			} else {
				if kpEnv.EnvParentID != envParentID {
					continue
				}
				base = []string{"keyableParents"}
			}
			envkey := s.activeGeneratedEnvkey(accountID, kp.ID)
			if envkey == nil {
				continue
			}
			path := append(append([]string{}, base...), kp.ID, asString(envkey["id"]), "localOverrides", "data")
			// TS ties localOverrides distribution to a newly generated locals
			// env key; an existing key was already shared when it was created.
			if !envNew {
				continue
			}
			if err := wrap(path, envKey, envkey["pubkey"]); err != nil {
				return false, err
			}
			if envkey["pubkey"] != nil {
				hasKeyable = true
			}
		}
	}
	return hasKeyable, nil
}

// distributeInheritance writes override snapshots and keys for committed
// environments and for siblings that inherit from a committed base.
type commitOutput struct {
	blobs     map[string]any
	keys      map[string]any
	envsAfter map[string]any
}

func (s *stateStore) distributeInheritance(accountID string, envIDs []string, envStates map[string]map[string]any, out *commitOutput) (bool, error) {
	blobs, keys, envsAfter := out.blobs, out.keys, out.envsAfter
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return false, err
	}
	hasKeyable := false
	seen := map[string]bool{}

	write := func(inheritingID, baseID string, cells map[string]any) error {
		id := inheritingID + "||" + baseID
		if seen[id] {
			return nil
		}
		seen[id] = true
		if len(cells) == 0 && s.configKey(accountID, configComposite(inheritingID, "env", baseID)) == "" {
			// Nothing to snapshot and no existing part: do not mint a key for an
			// empty override (matches optimizeEmptyEnvs).
			return nil
		}

		overrideKeyExisted := s.configKey(accountID, configComposite(inheritingID, "env", baseID)) != ""
		key, err := s.ensureOverrideKey(accountID, inheritingID, baseID, cells)
		if err != nil {
			return err
		}
		sealed, err := sealOverrideSnapshot(cells, key)
		if err != nil {
			return err
		}
		envParentID := asString(asMap(s.graph(accountID)[inheritingID])["envParentId"])
		parentBlobs := asMap(blobs[envParentID])
		if parentBlobs == nil {
			parentBlobs = map[string]any{"environments": map[string]any{}}
			blobs[envParentID] = parentBlobs
		}
		environments := asMap(parentBlobs["environments"])
		if environments == nil {
			environments = map[string]any{}
			parentBlobs["environments"] = environments
		}
		envBlob := asMap(environments[inheritingID])
		if envBlob == nil {
			envBlob = map[string]any{}
			environments[inheritingID] = envBlob
		}
		overrides := asMap(envBlob["inheritanceOverrides"])
		if overrides == nil {
			overrides = map[string]any{}
			envBlob["inheritanceOverrides"] = overrides
		}
		overrides[baseID] = sealed
		envsAfter[configComposite(inheritingID, "env", baseID)] = map[string]any{"key": key, "env": cells}

		// TS only wraps override keys when it just generated one; an existing
		// override key was distributed when the relationship was created.
		if !overrideKeyExisted {
			addedKeyable, err := s.wrapOverrideKey(accountID, keys, inheritingID, baseID, key, privkey)
			if err != nil {
				return err
			}
			hasKeyable = hasKeyable || addedKeyable
		}
		return nil
	}

	for _, envID := range envIDs {
		env := asMap(s.graph(accountID)[envID])
		if env == nil || asString(env["type"]) != "environment" {
			continue
		}
		snapshots, err := s.overrideSnapshots(accountID, envID, envStates)
		if err != nil {
			return false, err
		}
		for baseID, snap := range snapshots {
			if snap == nil {
				continue
			}
			if err := write(envID, baseID, snap.Cells); err != nil {
				return false, err
			}
		}
	}

	for _, baseEnvID := range envIDs {
		if base := asMap(s.graph(accountID)[baseEnvID]); base == nil || asString(base["type"]) != "environment" {
			continue
		}
		for _, siblingID := range s.baseSiblings(accountID, baseEnvID) {
			vars, err := s.variablesForCommit(accountID, siblingID, envStates)
			if err != nil {
				return false, fmt.Errorf("refresh inheriting sibling %s: %w", siblingID, err)
			}
			references := false
			for _, raw := range vars {
				if asString(asMap(raw)["inheritsEnvironmentId"]) == baseEnvID {
					references = true
					break
				}
			}
			if !references {
				continue
			}
			snapshots, err := s.overrideSnapshots(accountID, siblingID, envStates)
			if err != nil {
				return false, err
			}
			snap := snapshots[baseEnvID]
			if snap == nil {
				continue
			}
			if err := write(siblingID, baseEnvID, snap.Cells); err != nil {
				return false, err
			}
		}
	}
	return hasKeyable, nil
}

// inheritanceRepairReport builds the dry-run payload for COMMIT_ENVS
// {repairInheritance:true, dryRun:true}.
func (s *stateStore) inheritanceRepairReport(accountID string, payload map[string]any) (map[string]any, error) {
	ids := asSlice(payload["pendingEnvironmentIds"])
	if len(ids) != 1 {
		return nil, fmt.Errorf("repair inheritance requires exactly one environment")
	}
	report, err := s.inheritanceReportFor(accountID, asString(ids[0]))
	if err != nil {
		return nil, err
	}
	return map[string]any{"type": "inheritanceRepairReport", "report": report}, nil
}

// mergeKeyMaps deep-merges src into dst (maps only).
func mergeKeyMaps(dst, src map[string]any) {
	for k, v := range src {
		if sub, ok := v.(map[string]any); ok {
			target := asMap(dst[k])
			if target == nil {
				target = map[string]any{}
				dst[k] = target
			}
			mergeKeyMaps(target, sub)
			continue
		}
		dst[k] = v
	}
}
