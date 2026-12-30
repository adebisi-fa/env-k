package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
	"github.com/envkey/envkey/public/sdks/envkey-source/crypto"
)

type sealedPart = map[string]any

func sealSymmetricPart(plaintext []byte, key string) (sealedPart, error) {
	if key == "" {
		return nil, errors.New("missing config key")
	}
	encrypted := crypto.EncryptSymmetric(plaintext, []byte(key))
	raw, err := json.Marshal(encrypted)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func pendingForEnvironment(updates []any, envID string) []any {
	var out []any
	for _, raw := range updates {
		action := asMap(raw)
		meta := asMap(action["meta"])
		if asString(meta["environmentId"]) == envID {
			out = append(out, raw)
		}
	}
	return out
}

func stripPendingAt(action any) any {
	obj := asMap(action)
	if obj == nil {
		return action
	}
	out := map[string]any{}
	for k, v := range obj {
		out[k] = v
	}
	meta := asMap(obj["meta"])
	if meta != nil {
		clonedMeta := map[string]any{}
		for k, v := range meta {
			if k == "pendingAt" {
				continue
			}
			clonedMeta[k] = v
		}
		out["meta"] = clonedMeta
	}
	return out
}

func (s *stateStore) environmentIDs(accountID string) []string {
	graph := s.graph(accountID)
	var out []string
	for id, raw := range graph {
		obj := asMap(raw)
		if asString(obj["type"]) == "environment" {
			out = append(out, id)
		}
	}
	return out
}

func (s *stateStore) baseSiblings(accountID, envID string) []string {
	graph := s.graph(accountID)
	env := asMap(graph[envID])
	if env == nil {
		return nil
	}
	envParentID := asString(env["envParentId"])
	var out []string
	for id, raw := range graph {
		obj := asMap(raw)
		if id == envID || asString(obj["type"]) != "environment" {
			continue
		}
		if asString(obj["envParentId"]) != envParentID {
			continue
		}
		if isSub, _ := obj["isSub"].(bool); isSub {
			continue
		}
		out = append(out, id)
	}
	return out
}

// commitEnvs mirrors core_process handlers/envs.ts COMMIT_ENVS for the
// recorded subset: pending updates -> encrypted UPDATE_ENVS, apply the API
// graph diffs, verify keyables, then merge the post-commit state.
// mergeInitBlobs deep-merges initEnvs blobs into the commit blobs.
func mergeInitBlobs(dst, src map[string]any) {
	for envParentID, rawParent := range src {
		parent := asMap(dst[envParentID])
		if parent == nil {
			parent = map[string]any{}
			dst[envParentID] = parent
		}
		srcParent := asMap(rawParent)
		for section, rawSection := range srcParent {
			container := asMap(parent[section])
			if container == nil {
				container = map[string]any{}
				parent[section] = container
			}
			for key, value := range asMap(rawSection) {
				container[key] = value
			}
		}
	}
}

// commitEnvs retries a client commit after an outdated graph by rebuilding
// the envelope from refreshed state, like the TS root-action re-dispatch.
func (s *stateStore) commitEnvs(accountID string, payload map[string]any, requestClient any, api apiPoster) error {
	err := s.commitEnvsAttempt(accountID, payload, requestClient, api, true)
	if err == nil || !isOutdatedGraphError(err) {
		return err
	}
	if refreshErr := s.refreshAfterOutdatedGraph(accountID, "envkey/api/UPDATE_ENVS", nil, requestClient, api); refreshErr != nil {
		return err
	}
	envIDs := s.pendingEnvironmentIDs(accountID)
	for _, raw := range asSlice(payload["pendingEnvironmentIds"]) {
		if id := asString(raw); id != "" {
			envIDs = append(envIDs, id)
		}
	}
	byParent := map[string]any{}
	for _, id := range envIDs {
		if env := asMap(s.graph(accountID)[id]); env != nil {
			byParent[asString(env["envParentId"])] = map[string]any{"envs": true, "changesets": true}
		}
	}
	if len(byParent) > 0 {
		if _, fetchErr := s.fetchEnvs(accountID, map[string]any{
			"byEnvParentId": byParent,
			"forceFull":     true,
		}, requestClient, api); fetchErr != nil {
			return err
		}
	}
	if s.hasPendingConflicts(accountID, envIDs) {
		return err
	}
	return s.commitEnvsAttempt(accountID, payload, requestClient, api, false)
}

func (s *stateStore) hasPendingConflicts(accountID string, envIDs []string) bool {
	updates := s.pendingEnvUpdates(accountID)
	for _, envID := range envIDs {
		pending := pendingForEnvironment(updates, envID)
		if len(pending) == 0 {
			continue
		}
		base, err := s.envBase(accountID, envID)
		if err != nil {
			return true
		}
		variables := asMap(base["variables"])
		for _, raw := range pending {
			action := asMap(raw)
			for _, opRaw := range asSlice(asMap(action["payload"])["reverse"]) {
				op := asMap(opRaw)
				path := asString(op["path"])
				if !strings.HasPrefix(path, "/variables/") {
					continue
				}
				parts := strings.Split(strings.TrimPrefix(path, "/variables/"), "/")
				key := parts[0]
				var current any
				if cell := asMap(variables[key]); cell != nil {
					current = cell
					for _, field := range parts[1:] {
						current = asMap(current)[field]
					}
				}
				if asString(op["op"]) == "remove" {
					if current != nil {
						return true
					}
					continue
				}
				if !jsonEqual(current, op["value"]) {
					return true
				}
			}
		}
	}
	return false
}

func (s *stateStore) commitEnvsAttempt(accountID string, payload map[string]any, requestClient any, api apiPoster, noRetry bool) error {
	acct := s.ensureAccount(accountID)
	if acct == nil {
		return errors.New("Authentication and decrypted privkey required")
	}
	if _, err := s.accountPrivkey(accountID); err != nil {
		return err
	}

	updates := s.pendingEnvUpdates(accountID)
	allPending := s.pendingEnvironmentIDs(accountID)
	initEnvs, _ := payload["initEnvs"].(bool)
	upgradeCrypto, _ := payload["upgradeCrypto"].(bool)
	repair, _ := payload["repairInheritance"].(bool)
	ignorePending := upgradeCrypto || repair

	requested := map[string]bool{}
	rawRequested, hasRequested := payload["pendingEnvironmentIds"]
	if hasRequested {
		for _, id := range asSlice(rawRequested) {
			requested[asString(id)] = true
		}
	}
	var envIDs []string
	if repair {
		// Repair targets explicit environments even when nothing is pending.
		for _, raw := range asSlice(payload["pendingEnvironmentIds"]) {
			envIDs = append(envIDs, asString(raw))
		}
		if len(envIDs) != 1 {
			return fmt.Errorf("repair inheritance requires exactly one environment")
		}
		bases, err := s.inheritedBaseIDs(accountID, envIDs[0], nil)
		if err != nil {
			return err
		}
		if len(bases) == 0 {
			return fmt.Errorf("%s has no inherited variables to repair", envIDs[0])
		}
	} else if hasRequested && len(requested) == 0 {
		// Explicit empty selection commits nothing, including initEnvs and
		// upgradeCrypto (TS uses the payload list directly in those modes).
	} else if (initEnvs || upgradeCrypto) && len(requested) > 0 {
		// COMMIT_ENVS {initEnvs|upgradeCrypto} acts on the requested
		// environments even when they have no pending updates yet.
		for _, raw := range asSlice(payload["pendingEnvironmentIds"]) {
			envIDs = append(envIDs, asString(raw))
		}
	} else {
		for _, id := range allPending {
			if len(requested) == 0 || requested[id] {
				envIDs = append(envIDs, id)
			}
		}
	}
	if len(envIDs) == 0 {
		// Nothing pending: a successful no-op commit (the UI can dispatch this
		// when a debounced auto-commit fires after a manual commit).
		acct["pendingEnvsUpdatedAt"] = nowMillis()
		return nil
	}

	// TS COMMIT_ENVS fetches any environment whose config keys/blobs are not
	// in state before building the payload. Without this, a direct core commit
	// fails with "environment ... is not fetched".
	missingParents := map[string]any{}
	for _, envID := range envIDs {
		if strings.Contains(envID, "|") {
			continue // locals are initialized separately
		}
		env := asMap(s.graph(accountID)[envID])
		if env == nil || asString(env["type"]) != "environment" {
			continue
		}
		envEntry := s.envEntry(accountID, envComposite(envID, "env"))
		// A keysOnly fetch stores {key, env:{}}. Treat that as unfetched, or a
		// later commit writes only the pending keys and drops the rest.
		if envEntry == nil ||
			(asString(envEntry["key"]) != "" && len(asMap(envEntry["env"])) == 0) ||
			s.envEntry(accountID, envComposite(envID, "meta")) == nil ||
			s.envEntry(accountID, envComposite(envID, "inherits")) == nil {
			missingParents[asString(env["envParentId"])] = map[string]any{"envs": true}
		}
	}
	if len(missingParents) > 0 {
		if _, err := s.fetchEnvs(accountID, map[string]any{
			"byEnvParentId": missingParents,
			"keysOnly":      false,
			"forceFull":     true,
		}, requestClient, api); err != nil {
			return err
		}
	}

	graph := s.graph(accountID)
	message := asString(payload["message"])
	blobs := map[string]any{}
	envsAfter := map[string]any{}
	changesetsAfter := map[string]any{}

	// Self-heal (fork improvement over TS): pending updates persist across
	// core restarts but fetched changeset keys do not (persistence.ts parity),
	// so a commit after a restart dead-ended with "missing changesets
	// symmetric key" until the user happened to reopen that env in a client
	// that fetches. Fetch the changeset keys for envs that lack them first;
	// applyFetchedEnvs merges keys without clobbering existing state. Envs the
	// API has no key for at all are repaired through initEnvs below.
	if !upgradeCrypto {
		missingParents := map[string]any{}
		for _, envID := range envIDs {
			if asString(asMap(asMap(acct["changesets"])[envID])["key"]) != "" {
				continue
			}
			env := asMap(graph[envID])
			if env == nil || asString(env["type"]) != "environment" {
				continue
			}
			missingParents[asString(env["envParentId"])] = map[string]any{"changesets": true}
		}
		if len(missingParents) > 0 {
			if s.logf != nil {
				s.logf("commit self-heal: fetching changeset keys for %d env parent(s)", len(missingParents))
			}
			if _, err := s.fetchEnvs(accountID, map[string]any{
				"byEnvParentId": missingParents,
				"keysOnly":      true,
				"forceFull":     true,
			}, requestClient, api); err != nil {
				return err
			}
			for _, envID := range envIDs {
				if asString(asMap(asMap(acct["changesets"])[envID])["key"]) != "" {
					continue
				}
				if env := asMap(graph[envID]); env != nil && asString(env["type"]) == "environment" && s.logf != nil {
					s.logf("commit self-heal: API returned no changeset key for env %s (env parent %s)", envID, asString(env["envParentId"]))
				}
			}
		}
	}

	// Self-heal part 2: an environment initialized while empty under
	// org.optimizeEmptyEnvs is marked updated without a changeset key, so
	// neither FETCH_ENVS nor the session init sweep (which only visits envs
	// with envUpdatedAt == 0) ever creates one. A plain commit for such an env
	// dead-ended on "missing changesets symmetric key" even though no history
	// exists to read. Initializing generates the key, reuses the existing
	// config keys and writes an IMPORT_ENVIRONMENT changeset for the current
	// values. Only envs with pending edits are repaired; upgradeCrypto and
	// repairInheritance keep their own key handling.
	repairChangesets := map[string]bool{}
	if !upgradeCrypto && !ignorePending {
		for _, envID := range envIDs {
			if asString(asMap(asMap(acct["changesets"])[envID])["key"]) != "" {
				continue
			}
			if len(pendingForEnvironment(updates, envID)) == 0 {
				continue
			}
			if env := asMap(graph[envID]); env == nil || asString(env["type"]) != "environment" {
				continue
			}
			repairChangesets[envID] = true
		}
	}

	var initIDs []string
	for _, envID := range envIDs {
		env := asMap(graph[envID])
		if env != nil && asString(env["type"]) != "environment" {
			env = nil // locals ids can collide with appUserGrant ids
		}
		localsUserID := ""
		envParentID := ""
		if env == nil {
			// Locals ids ("parentId|userId") have no graph object; initEnvs
			// initializes them like new environments.
			if initEnvs {
				initIDs = append(initIDs, envID)
				continue
			}
			parts := split2(envID, "|")
			envParentID, localsUserID = parts[0], parts[1]
			if envParentID == "" || localsUserID == "" {
				return fmt.Errorf("environment %s not found", envID)
			}
			if parent := asMap(graph[envParentID]); parent == nil {
				return fmt.Errorf("env parent %s not found for locals %s", envParentID, envID)
			}
		} else {
			envParentID = asString(env["envParentId"])
		}
		envEntry := s.envEntry(accountID, envComposite(envID, "env"))
		metaEntry := s.envEntry(accountID, envComposite(envID, "meta"))
		inheritsEntry := s.envEntry(accountID, envComposite(envID, "inherits"))
		if initEnvs || (repairChangesets[envID] && envEntry != nil) {
			// initEnvs initializes any requested environment whose config or
			// changeset key is missing (reused base envs included), matching
			// envParamsForEnvironments({initEnvs:true}). repairChangesets
			// narrows this to a plain commit whose changeset key is absent
			// everywhere; an unfetched env still fails closed below.
			changesetKey := asString(asMap(asMap(acct["changesets"])[envID])["key"])
			if envEntry == nil || changesetKey == "" {
				if repairChangesets[envID] && s.logf != nil {
					s.logf("commit self-heal: creating missing changeset key for env %s", envID)
				}
				initIDs = append(initIDs, envID)
				continue
			}
		}
		if localsUserID != "" {
			changesetKey := asString(asMap(asMap(acct["changesets"])[envID])["key"])
			if envEntry == nil || metaEntry == nil ||
				s.configKey(accountID, configComposite(envID, "env", "")) == "" ||
				s.configKey(accountID, configComposite(envID, "meta", "")) == "" ||
				changesetKey == "" {
				// First local override: initialize the locals envelope and its
				// keys (initEnvParams handles locals composites).
				initIDs = append(initIDs, envID)
				continue
			}
		}
		if envEntry == nil || metaEntry == nil || (localsUserID == "" && inheritsEntry == nil) {
			return fmt.Errorf("environment %s is not fetched (envs need fetch)", envID)
		}
		envKey := asString(envEntry["key"])
		metaKey := asString(metaEntry["key"])
		inheritsKey := ""
		if localsUserID == "" {
			inheritsKey = asString(inheritsEntry["key"])
		}
		if envKey == "" || metaKey == "" || (localsUserID == "" && inheritsKey == "") {
			// Optimized-empty environments are initialized without symmetric
			// keys. Generate the missing keys once content is committed, while
			// still emitting plaintext empty blobs when the env stays empty.
			initIDs = append(initIDs, envID)
			continue
		}

		envPending := pendingForEnvironment(updates, envID)
		if ignorePending {
			envPending = nil
		}
		var envWithMeta map[string]any
		var err error
		if ignorePending {
			envWithMeta, err = s.envBase(accountID, envID)
		} else {
			envWithMeta, err = s.pendingEnvWithMetaFrom(updates, accountID, envID)
		}
		if err != nil {
			return err
		}
		envPlain := asMap(envWithMeta["variables"])
		inheritsPlain := asMap(envWithMeta["inherits"])
		envRaw, err := json.Marshal(envPlain)
		if err != nil {
			return err
		}
		// Rebuild meta from the variables actually present. Copying the
		// previous meta resurrects deleted keys: envBase overlays meta-only
		// cells back into the env on the next read/commit.
		metaVariables := map[string]any{}
		for key, rawCell := range envPlain {
			cell := asMap(rawCell)
			entry := map[string]any{}
			for _, field := range []string{"inheritsEnvironmentId", "isEmpty", "isUndefined"} {
				if value, ok := cell[field]; ok {
					entry[field] = value
				}
			}
			metaVariables[key] = entry
		}
		metaPlain := map[string]any{"variables": metaVariables, "inherits": inheritsPlain}
		metaRaw, err := json.Marshal(metaPlain)
		if err != nil {
			return err
		}
		var inheritsRaw []byte
		if localsUserID == "" {
			inheritsRaw, err = json.Marshal(map[string]any{"inherits": inheritsPlain})
			if err != nil {
				return err
			}
		}

		changesetsEntry := asMap(asMap(acct["changesets"])[envID])
		changesetKey := asString(changesetsEntry["key"])
		if !upgradeCrypto && changesetKey == "" {
			return fmt.Errorf("missing changesets symmetric key for environment %s", envID)
		}
		var changesetsRaw []byte
		if !upgradeCrypto {
			actions := make([]any, 0, len(envPending))
			for _, action := range envPending {
				actions = append(actions, stripPendingAt(action))
			}
			changesetPayload := map[string]any{"actions": actions}
			changesetMessage := message
			if repair {
				if changesetMessage == "" {
					changesetMessage = "repair inheritance overrides"
				}
			}
			if changesetMessage != "" {
				changesetPayload["message"] = changesetMessage
			}
			changesetsRaw, err = json.Marshal([]any{changesetPayload})
			if err != nil {
				return err
			}
		}

		envSealed, err := sealSymmetricPart(envRaw, envKey)
		if err != nil {
			return err
		}
		metaSealed, err := sealSymmetricPart(metaRaw, metaKey)
		if err != nil {
			return err
		}
		var inheritsSealed map[string]any
		if localsUserID == "" {
			inheritsSealed, err = sealSymmetricPart(inheritsRaw, inheritsKey)
			if err != nil {
				return err
			}
		}
		var changesetSealed map[string]any
		if !upgradeCrypto {
			changesetSealed, err = sealSymmetricPart(changesetsRaw, changesetKey)
			if err != nil {
				return err
			}
		}

		parentBlobs := asMap(blobs[envParentID])
		if parentBlobs == nil {
			parentBlobs = map[string]any{"environments": map[string]any{}, "locals": map[string]any{}}
			blobs[envParentID] = parentBlobs
		}
		if localsUserID != "" {
			locals := asMap(parentBlobs["locals"])
			if locals == nil {
				locals = map[string]any{}
				parentBlobs["locals"] = locals
			}
			envBlob := asMap(locals[localsUserID])
			if envBlob == nil {
				envBlob = map[string]any{}
				locals[localsUserID] = envBlob
			}
			envBlob["env"] = envSealed
			envBlob["meta"] = metaSealed
			if changesetSealed != nil {
				envBlob["changesets"] = changesetSealed
			}
		} else {
			environments := asMap(parentBlobs["environments"])
			if environments == nil {
				environments = map[string]any{}
				parentBlobs["environments"] = environments
			}
			envBlob := map[string]any{
				"env":      envSealed,
				"meta":     metaSealed,
				"inherits": inheritsSealed,
			}
			if changesetSealed != nil {
				envBlob["changesets"] = changesetSealed
			}
			environments[envID] = envBlob
		}

		envsAfter[envComposite(envID, "env")] = map[string]any{"key": envKey, "env": envPlain}
		envsAfter[envComposite(envID, "meta")] = map[string]any{"key": metaKey, "env": metaPlain}
		if localsUserID == "" {
			envsAfter[envComposite(envID, "inherits")] = map[string]any{
				"key": inheritsKey,
				"env": map[string]any{"inherits": inheritsPlain},
			}
		} else {
			// TS leaves an empty locals inherits composite (no key), which is
			// part of the post-commit state patch.
			envsAfter[envComposite(envID, "inherits")] = map[string]any{
				"env": map[string]any{"inherits": map[string]any{}},
			}
		}
		if !upgradeCrypto {
			existingChangesets := changesetsEntry["changesets"]
			if existingChangesets == nil {
				existingChangesets = []any{}
			}
			changesetsAfter[envID] = map[string]any{
				"key":        changesetKey,
				"changesets": existingChangesets,
			}
		}
	}

	var initResult *initEnvResult
	var err error
	if len(initIDs) > 0 {
		var initOpts *initEnvOptions
		if !initEnvs && !upgradeCrypto {
			// Normal commits keep their pending changeset; only real initEnvs
			// calls substitute the synthetic IMPORT_ENVIRONMENT changeset.
			pending := map[string][]any{}
			for _, envID := range initIDs {
				pending[envID] = pendingForEnvironment(updates, envID)
			}
			initOpts = &initEnvOptions{message: message, pending: pending}
		} else if upgradeCrypto && !initEnvs {
			// TS upgradeCrypto does not generate changeset keys or blobs.
			initOpts = &initEnvOptions{noChangesets: true}
		}
		initResult, err = s.initEnvParams(accountID, initIDs, initOpts)
		if err != nil {
			return err
		}
		mergeInitBlobs(blobs, initResult.blobs)
		for composite, value := range initResult.envsAfter {
			envsAfter[composite] = value
		}
		for envID, value := range initResult.changesetsAfter {
			changesetsAfter[envID] = value
		}
	}
	keys := map[string]any{}
	privkey, err := s.accountPrivkey(accountID)
	if err != nil {
		return err
	}
	hasKeyable, err := s.distributeEnvPartKeys(accountID, envIDs, keys, privkey)
	if err != nil {
		return err
	}
	localsKeyable, err := s.distributeLocalsPartKeys(accountID, envIDs, envsAfter, keys, privkey)
	if err != nil {
		return err
	}
	hasKeyable = hasKeyable || localsKeyable
	envStates := map[string]map[string]any{}
	for _, envID := range envIDs {
		if vars := asMap(asMap(envsAfter[envComposite(envID, "env")])["env"]); vars != nil {
			envStates[envID] = vars
		}
	}
	inheritanceKeyable, inheritanceErr := s.distributeInheritance(accountID, envIDs, envStates, &commitOutput{
		blobs: blobs, keys: keys, envsAfter: envsAfter,
	})
	if inheritanceErr != nil {
		// upgradeCrypto/initEnvs must not be blocked by legacy invalid
		// inheritance metadata; normal commits and repair stay fail-closed.
		if !upgradeCrypto && !initEnvs {
			return inheritanceErr
		}
		if s.logf != nil {
			s.logf("skipping inheritance distribution: %v", inheritanceErr)
		}
	} else {
		hasKeyable = hasKeyable || inheritanceKeyable
	}

	apiPayload := map[string]any{"keys": keys, "blobs": blobs}
	if upgradeCrypto {
		apiPayload["upgradeCrypto"] = true
	}
	if initResult != nil && initResult.keys != nil {
		mergeKeyMaps(keys, initResult.keys)
	}
	if initResult != nil && initResult.trustChain != nil {
		apiPayload["encryptedByTrustChain"] = initResult.trustChain
	} else if hasKeyable {
		trustChain, err := s.signEnvsTrustChain(accountID)
		if err != nil {
			return err
		}
		apiPayload["encryptedByTrustChain"] = trustChain
	}

	apiRes, err := postAPI(api, s, accountID, "envkey/api/UPDATE_ENVS",
		apiPayload,
		requestClient, []string{"orgAction", "updateEnvsAction"}, s.graphUpdatedAt(accountID), nil, noRetry)
	if err != nil {
		return err
	}

	if diffs, ok := apiRes["diffs"]; ok && diffs != nil {
		raw, err := json.Marshal(diffs)
		if err != nil {
			return err
		}
		updated, err := coreproc.ApplyPatch(graph, raw)
		if err != nil {
			return fmt.Errorf("applying UPDATE_ENVS graph diffs: %w", err)
		}
		graph, _ = updated.(map[string]any)
		if acct["graph"] != nil {
			acct["graph"] = graph
		}
	}
	if updatedAt, ok := apiRes["graphUpdatedAt"]; ok {
		acct["graphUpdatedAt"] = updatedAt
	}

	if err := s.verifySessionKeyables(accountID); err != nil {
		return err
	}

	// Remove committed updates, then merge the post-commit plaintext state.
	// upgradeCrypto ignores pending edits (TS passes pendingEnvUpdates=[]);
	// repair ignores them but must leave them pending for a later commit.
	if !ignorePending {
		remaining := make([]any, 0, len(updates))
		committed := map[string]bool{}
		for _, id := range envIDs {
			committed[id] = true
		}
		for _, raw := range updates {
			meta := asMap(asMap(raw)["meta"])
			if !committed[asString(meta["environmentId"])] {
				remaining = append(remaining, raw)
			}
		}
		acct["pendingEnvUpdates"] = remaining
	}

	envs := asMap(acct["envs"])
	if envs == nil {
		envs = map[string]any{}
		acct["envs"] = envs
	}
	for composite, value := range envsAfter {
		envs[composite] = value
	}
	changesets := asMap(acct["changesets"])
	if changesets == nil {
		changesets = map[string]any{}
		acct["changesets"] = changesets
	}
	for envID, value := range changesetsAfter {
		changesets[envID] = value
	}
	envsFetchedAt := asMap(acct["envsFetchedAt"])
	if envsFetchedAt == nil {
		envsFetchedAt = map[string]any{}
		acct["envsFetchedAt"] = envsFetchedAt
	}
	for _, envID := range envIDs {
		env := asMap(graph[envID])
		if env != nil && asString(env["type"]) != "environment" {
			env = nil // locals ids can collide with appUserGrant ids
		}
		if env == nil {
			continue
		}
		envParentID := asString(env["envParentId"])
		if updated, ok := asMap(graph[envParentID])["envsOrLocalsUpdatedAt"]; ok {
			envsFetchedAt[envParentID] = updated
		}
	}
	acct["pendingEnvsUpdatedAt"] = nowMillis()
	return nil
}
