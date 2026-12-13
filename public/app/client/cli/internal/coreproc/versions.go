package coreproc

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
)

// VersionParams mirrors Client.Env.ListVersionsParams / TargetVersionParams.
type VersionParams struct {
	EnvParentID   string
	EnvironmentID string
	EntryKeys     []string
	CreatedAfter  *int64
	Reverse       bool
	Version       int
}

// VersionChangesets mirrors getChangesets (client/versions.ts): the changesets
// for one environment, oldest first (newest first in reverse mode), with
// actions filtered to the environment and entry keys. Changesets whose
// filtered action list is empty are dropped. Changesets at or before
// CreatedAfter yield no actions.
func (s *State) VersionChangesets(params VersionParams) []Changeset {
	blob, ok := s.Changesets[params.EnvironmentID]
	if !ok || blob.Changesets == nil {
		return nil
	}
	out := make([]Changeset, 0, len(blob.Changesets))
	for _, c := range blob.Changesets {
		var actions []ChangesetAction
		if params.CreatedAfter == nil || c.CreatedAt > *params.CreatedAfter {
			for _, action := range c.Actions {
				if actionMatchesParams(action, params) {
					actions = append(actions, action)
				}
			}
		}
		if len(actions) == 0 {
			continue
		}
		if params.Reverse {
			for i, j := 0, len(actions)-1; i < j; i, j = i+1, j-1 {
				actions[i], actions[j] = actions[j], actions[i]
			}
		}
		c.Actions = actions
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if params.Reverse {
			return out[i].CreatedAt > out[j].CreatedAt
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

// ActionsForVersion mirrors getActionsForVersion: the first abs(version)
// replayable actions across the version's changesets.
func (s *State) ActionsForVersion(params VersionParams) []ChangesetAction {
	changesets := s.VersionChangesets(params)
	actions := make([]ChangesetAction, 0)
	entryKeys := params.EntryKeys
	for _, c := range changesets {
		for _, action := range c.Actions {
			actions = append(actions, action)
		}
	}
	filtered := make([]ChangesetAction, 0, len(actions))
	for _, action := range actions {
		if actionMatchesParams(action, VersionParams{
			EnvParentID:   params.EnvParentID,
			EnvironmentID: params.EnvironmentID,
			EntryKeys:     entryKeys,
		}) {
			filtered = append(filtered, action)
		}
	}
	limit := absInt(params.Version)
	if limit < len(filtered) {
		filtered = filtered[:limit]
	}
	return filtered
}

// EnvWithMetaForActions mirrors getEnvWithMetaForActions: replay diffs (or
// reverse diffs) onto base, force-applying failed add/replace ops. A nil base
// starts from an empty env document.
func EnvWithMetaForActions(actions []ChangesetAction, base map[string]any, reverseDiffs bool) map[string]any {
	res := base
	if res == nil {
		res = map[string]any{
			"inherits":  map[string]any{},
			"variables": map[string]any{},
		}
	}
	for _, action := range actions {
		patch := action.Payload.Diffs
		if reverseDiffs {
			patch = action.Payload.Reverse
		}
		res = forceApplyPatch(res, patch)
	}
	return res
}

// EnvWithMetaForVersion mirrors getEnvWithMetaForVersion. With entryKeys it
// scopes to those keys: the replayed value for each selected key comes from
// the version replay, every other key comes from the pending env (both
// variables and inherits).
func (s *State) EnvWithMetaForVersion(params VersionParams) (map[string]any, error) {
	if params.Reverse && params.Version > 0 {
		return nil, errors.New("When 'reverse' flag is passed, version must be 0 or a negative integer representing the number of versions *back* from the current value.")
	}

	actions := s.ActionsForVersion(params)
	var base map[string]any
	if params.Reverse {
		variables, inherits := s.EnvVariables(params.EnvironmentID)
		doc, err := EnvDoc(variables, inherits)
		if err != nil {
			return nil, err
		}
		base = doc
	}
	replayed := EnvWithMetaForActions(actions, base, params.Reverse)

	if len(params.EntryKeys) == 0 {
		return replayed, nil
	}

	pending, err := s.pendingEnvWithMeta(params.EnvParentID, params.EnvironmentID)
	if err != nil {
		return nil, err
	}
	return scopeVersionEnv(pending, replayed, params.EntryKeys), nil
}

// pendingEnvWithMeta mirrors getPendingEnvWithMeta: the committed env with the
// queued pending patches replay-applied.
func (s *State) pendingEnvWithMeta(envParentID, environmentID string) (map[string]any, error) {
	variables, inherits := s.EnvVariables(environmentID)
	doc, err := EnvDoc(variables, inherits)
	if err != nil {
		return nil, err
	}
	for _, action := range s.PendingUpdates(envParentID, environmentID) {
		doc = forceApplyPatch(doc, action.Diffs)
	}
	return doc, nil
}

// scopeVersionEnv mirrors the entryKeys branch of getEnvWithMetaForVersion.
func scopeVersionEnv(pending, replayed map[string]any, entryKeys []string) map[string]any {
	scoped := make(map[string]bool, len(entryKeys))
	for _, key := range entryKeys {
		scoped[key] = true
	}

	variables := map[string]any{}
	for key, value := range DocVariables(pending) {
		if !scoped[key] {
			variables[key] = value
		}
	}
	for key, value := range DocVariables(replayed) {
		if scoped[key] {
			variables[key] = value
		}
	}

	inherits := map[string]any{}
	for id, keys := range docInherits(pending) {
		kept := make([]string, 0, len(keys))
		for _, key := range keys {
			if !scoped[key] {
				kept = append(kept, key)
			}
		}
		if len(kept) > 0 {
			inherits[id] = stringSliceAny(kept)
		}
	}
	for id, keys := range docInherits(replayed) {
		kept := make([]string, 0, len(keys))
		for _, key := range keys {
			if scoped[key] {
				kept = append(kept, key)
			}
		}
		if len(kept) == 0 {
			continue
		}
		existing := anyStringSlice(inherits[id])
		merged := append(existing, kept...)
		inherits[id] = stringSliceAny(uniqueStrings(merged))
	}

	return map[string]any{"inherits": inherits, "variables": variables}
}

// LatestVersionNumber mirrors getLatestVersionNumber: the total action count,
// or 0 in reverse mode.
func (s *State) LatestVersionNumber(params VersionParams) int {
	if params.Reverse {
		return 0
	}
	total := 0
	for _, c := range s.VersionChangesets(params) {
		total += len(c.Actions)
	}
	return total
}

// ChangesetForVersion mirrors getChangesetForVersion. Version numbering is
// 1-based in forward mode; abs(version) selects the action in reverse mode.
func (s *State) ChangesetForVersion(params VersionParams) *Changeset {
	changesets := s.VersionChangesets(params)
	i := 1
	if params.Reverse {
		i = 0
	}
	for ci := range changesets {
		for range changesets[ci].Actions {
			if i == absInt(params.Version) {
				copy := changesets[ci]
				return &copy
			}
			i++
		}
	}
	return nil
}

// VersionForChangeset mirrors getVersionForChangeset: the last version number
// contained in the 1-based changeset number (negative in reverse mode).
func (s *State) VersionForChangeset(params VersionParams, changesetNumber int) (int, error) {
	changesets := s.VersionChangesets(params)
	changesetCounter := 1
	versionCounter := 1
	if params.Reverse {
		changesetCounter = 0
		versionCounter = 0
	}
	for _, c := range changesets {
		if changesetCounter == changesetNumber {
			total := versionCounter + len(c.Actions)
			if params.Reverse {
				return -total, nil
			}
			return total, nil
		}
		changesetCounter++
		versionCounter += len(c.Actions)
	}
	return 0, errors.New("Invalid changeset commit number!")
}

// ChangesetCommitNumber mirrors getChangesetCommitNumber.
func (s *State) ChangesetCommitNumber(params VersionParams, changeset Changeset) (int, error) {
	changesets := s.VersionChangesets(params)
	index := -1
	for i, c := range changesets {
		if c.CreatedAt == changeset.CreatedAt {
			index = i
			break
		}
	}
	if index == -1 {
		return 0, errors.New("Changeset commit not found!")
	}
	if params.Reverse {
		return index * -1, nil
	}
	return index + 1, nil
}

// EntryKeysForVersion mirrors getEntryKeysForVersion: the unique entry keys
// touched by the version's actions, in encounter order.
func (s *State) EntryKeysForVersion(params VersionParams) []string {
	keys := []string{}
	for _, action := range s.ActionsForVersion(params) {
		keys = append(keys, action.Meta.EntryKeys...)
	}
	return uniqueStrings(keys)
}

func actionMatchesParams(action ChangesetAction, params VersionParams) bool {
	if action.Meta.EnvParentID != params.EnvParentID ||
		action.Meta.EnvironmentID != params.EnvironmentID {
		return false
	}
	if len(params.EntryKeys) == 0 {
		return true
	}
	return intersectsStrings(params.EntryKeys, action.Meta.EntryKeys)
}

func intersectsStrings(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, value := range in {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func docInherits(doc map[string]any) map[string][]string {
	out := map[string][]string{}
	raw, _ := doc["inherits"].(map[string]any)
	for id, value := range raw {
		out[id] = anyStringSlice(value)
	}
	return out
}

func anyStringSlice(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// VariableOrderForVersion mirrors the Object.keys order of the variables in
// getEnvWithMetaForVersion: replay insertion order (committed order first in
// reverse mode), with pending keys before replayed keys when entryKeys scopes
// the result. Go maps lose insertion order, so the show table uses this.
func (s *State) VariableOrderForVersion(params VersionParams) ([]string, error) {
	if params.Reverse && params.Version > 0 {
		return nil, errors.New("When 'reverse' flag is passed, version must be 0 or a negative integer representing the number of versions *back* from the current value.")
	}
	actions := s.ActionsForVersion(params)
	order := []string{}
	if params.Reverse {
		variables, _ := s.EnvVariables(params.EnvironmentID)
		order = orderedJSONKeys(variables)
	}
	for _, action := range actions {
		patch := action.Payload.Diffs
		if params.Reverse {
			patch = action.Payload.Reverse
		}
		order = applyVariableOrder(order, patch)
	}
	if len(params.EntryKeys) == 0 {
		return order, nil
	}

	pendingOrder := []string{}
	variables, _ := s.EnvVariables(params.EnvironmentID)
	pendingOrder = orderedJSONKeys(variables)
	for _, action := range s.PendingUpdates(params.EnvParentID, params.EnvironmentID) {
		pendingOrder = applyVariableOrder(pendingOrder, action.Diffs)
	}
	scoped := make(map[string]bool, len(params.EntryKeys))
	for _, key := range params.EntryKeys {
		scoped[key] = true
	}
	out := make([]string, 0, len(pendingOrder)+len(order))
	for _, key := range pendingOrder {
		if !scoped[key] {
			out = append(out, key)
		}
	}
	for _, key := range order {
		if scoped[key] {
			out = append(out, key)
		}
	}
	return uniqueStrings(out), nil
}

// applyVariableOrder replays the order effects of a variables patch: add and
// replace append a newly created key, remove drops it, and a whole-object
// replace takes the patch value's JSON key order.
func applyVariableOrder(order []string, patch json.RawMessage) []string {
	if len(patch) == 0 || string(patch) == "null" {
		return order
	}
	var ops []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		From  string          `json:"from"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(patch, &ops); err != nil {
		return order
	}
	removeKey := func(keys []string, key string) []string {
		out := keys[:0]
		for _, k := range keys {
			if k != key {
				out = append(out, k)
			}
		}
		return out
	}
	hasKey := func(key string) bool {
		for _, k := range order {
			if k == key {
				return true
			}
		}
		return false
	}
	for _, op := range ops {
		tokens, err := patchTokens(op.Path)
		if err != nil || len(tokens) == 0 || tokens[0] != "variables" {
			continue
		}
		if len(tokens) == 1 {
			if (op.Op == "add" || op.Op == "replace") && len(op.Value) > 0 {
				order = orderedJSONKeys(op.Value)
			}
			continue
		}
		key := tokens[1]
		switch op.Op {
		case "add", "replace":
			if !hasKey(key) {
				order = append(order, key)
			}
		case "remove":
			order = removeKey(order, key)
		case "move", "copy":
			if !hasKey(key) {
				order = append(order, key)
			}
			if op.Op == "move" {
				fromTokens, err := patchTokens(op.From)
				if err == nil && len(fromTokens) == 2 && fromTokens[0] == "variables" {
					order = removeKey(order, fromTokens[1])
				}
			}
		}
	}
	return order
}

// forceApplyPatch mirrors forceApplyPatch (core/lib/utils/patch.ts): apply the
// patch, then force add/replace ops that failed by setting the value at the
// op path, creating missing parent objects. Failed ops of other kinds are
// ignored.
func forceApplyPatch(doc map[string]any, patch json.RawMessage) map[string]any {
	if len(patch) == 0 || string(patch) == "null" {
		return doc
	}
	var ops []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		From  string          `json:"from,omitempty"`
		Value json.RawMessage `json:"value,omitempty"`
	}
	if err := json.Unmarshal(patch, &ops); err != nil {
		return doc
	}
	for _, op := range ops {
		single, err := json.Marshal([]any{op})
		if err != nil {
			continue
		}
		applied, err := ApplyPatch(doc, single)
		if err == nil {
			if next, ok := applied.(map[string]any); ok {
				doc = next
			}
			continue
		}
		if op.Op != "add" && op.Op != "replace" {
			continue
		}
		hasValue := len(op.Value) > 0
		var value any
		if hasValue {
			_ = json.Unmarshal(op.Value, &value)
		}
		forceSet(doc, op.Path, value, hasValue)
	}
	return doc
}

// forceSet sets or unsets a JSON-pointer path, creating missing maps.
func forceSet(doc map[string]any, path string, value any, hasValue bool) {
	tokens, err := patchTokens(path)
	if err != nil || len(tokens) == 0 {
		return
	}
	var current any = doc
	for _, token := range tokens[:len(tokens)-1] {
		node, ok := current.(map[string]any)
		if !ok {
			return
		}
		next, ok := node[token]
		if !ok || next == nil {
			child := map[string]any{}
			node[token] = child
			current = child
			continue
		}
		current = next
	}
	last := tokens[len(tokens)-1]
	switch node := current.(type) {
	case map[string]any:
		if !hasValue {
			delete(node, last)
			return
		}
		node[last] = value
	case []any:
		index, err := strconv.Atoi(last)
		if err != nil || index < 0 || index >= len(node) {
			return
		}
		if hasValue {
			node[index] = value
		}
	}
}
