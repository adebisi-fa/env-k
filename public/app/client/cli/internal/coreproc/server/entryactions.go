package server

// Env editor entry actions (port-cli-to-go §7.2): CREATE/UPDATE/REMOVE_ENTRY
// are the envUpdateAction updateFn variants (handlers/envs.ts:60-83); the
// *_ENTRY_ROW actions fan one row edit out across the env parent's
// environments, gated by the same write-permission authz the TS handlers run
// (getEnvironmentPermissions / canUpdateLocals — both ported in coreproc).

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const (
	actionCreateEntry = "envkey/client/CREATE_ENTRY"
	actionUpdateEntry = "envkey/client/UPDATE_ENTRY"
	actionRemoveEntry = "envkey/client/REMOVE_ENTRY"

	actionCreateEntryRow = "envkey/client/CREATE_ENTRY_ROW"
	actionUpdateEntryRow = "envkey/client/UPDATE_ENTRY_ROW"
	actionRemoveEntryRow = "envkey/client/REMOVE_ENTRY_ROW"
)

var (
	errEntryAuth   = errors.New("Action requires authentication")
	errEntryWrite  = errors.New("User must have write permissions for all environments to update an entry")
	errEntryRemove = errors.New("User must have write permissions for all environments to remove an entry")
)

// graphForAuthz converts the raw account graph to the typed authz graph.
func graphForAuthz(raw map[string]any) (coreproc.Graph, error) {
	if raw == nil {
		return coreproc.Graph{}, nil
	}
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var g coreproc.Graph
	if err := json.Unmarshal(rawJSON, &g); err != nil {
		return nil, err
	}
	return g, nil
}

// entryAction applies the three entry updateFns through envUpdate.
func (s *stateStore) entryAction(accountID, actionType string, payload map[string]any, now int64, dispatch ...any) error {
	requestClient, api := dispatchParams(dispatch)
	entryKey := asString(payload["entryKey"])
	switch actionType {
	case actionCreateEntry:
		if entryKey == "" {
			return errors.New("invalid CREATE_ENTRY payload")
		}
		val := payload["val"]
		return s.envUpdate(accountID, actionType, payload, now, requestClient, api, func(env map[string]any) {
			asMap(env["variables"])[entryKey] = val
		})
	case actionUpdateEntry:
		newKey := asString(payload["newEntryKey"])
		if entryKey == "" || newKey == "" {
			return errors.New("invalid UPDATE_ENTRY payload")
		}
		return s.envUpdate(accountID, actionType, payload, now, requestClient, api, func(env map[string]any) {
			v := asMap(env["variables"])
			if cur, ok := v[entryKey]; ok {
				v[newKey] = cur
				delete(v, entryKey)
			}
		})
	case actionRemoveEntry:
		if entryKey == "" {
			return errors.New("invalid REMOVE_ENTRY payload")
		}
		return s.envUpdate(accountID, actionType, payload, now, requestClient, api, func(env map[string]any) {
			delete(asMap(env["variables"]), entryKey)
		})
	}
	return errors.New("internal: unknown entry action " + actionType)
}

// rowAction fans a row edit across environments (CREATE_ENTRY_ROW /
// UPDATE_ENTRY_ROW / REMOVE_ENTRY_ROW handlers). Like TS, the per-environment
// dispatches happen as the checks pass, so a later permission failure leaves
// earlier edits queued.
func (s *stateStore) rowAction(accountID, actionType string, payload map[string]any, now int64, dispatch ...any) error {
	requestClient, api := dispatchParams(dispatch)
	token, userID, _, _, _ := s.authIDs(accountID)
	if token == "" || userID == "" {
		return errEntryAuth
	}
	g, err := graphForAuthz(s.graph(accountID))
	if err != nil {
		return err
	}
	envParentID := asString(payload["envParentId"])
	entryKey := asString(payload["entryKey"])

	switch actionType {
	case actionCreateEntryRow:
		vals := asMap(payload["vals"])
		if vals == nil || entryKey == "" {
			return errors.New("invalid CREATE_ENTRY_ROW payload")
		}
		for envID, update := range vals {
			if !canUpdateEnvOrLocals(g, userID, envID) {
				return errEntryWrite
			}
			val := update
			if val == nil {
				val = map[string]any{"isUndefined": true}
			}
			p := map[string]any{
				"envParentId":   envParentID,
				"environmentId": envID,
				"entryKey":      entryKey,
				"val":           val,
			}
			if err := s.envUpdate(accountID, actionCreateEntry, p, now, requestClient, api, func(env map[string]any) {
				asMap(env["variables"])[entryKey] = val
			}); err != nil {
				return err
			}
		}
	case actionUpdateEntryRow:
		newKey := asString(payload["newEntryKey"])
		if entryKey == "" || newKey == "" {
			return errors.New("invalid UPDATE_ENTRY_ROW payload")
		}
		for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
			if env.IsSub {
				continue
			}
			if !g.EnvPermissions(userID, env.ID)["write"] {
				return errEntryWrite
			}
			envWithMeta, err := s.pendingEnvWithMeta(accountID, env.ID)
			if err != nil {
				return err
			}
			if _, ok := asMap(envWithMeta["variables"])[entryKey]; !ok {
				continue
			}
			p := map[string]any{
				"envParentId":   envParentID,
				"environmentId": env.ID,
				"entryKey":      entryKey,
				"newEntryKey":   newKey,
			}
			if err := s.envUpdate(accountID, actionUpdateEntry, p, now, requestClient, api, func(env map[string]any) {
				v := asMap(env["variables"])
				if cur, ok := v[entryKey]; ok {
					v[newKey] = cur
					delete(v, entryKey)
				}
			}); err != nil {
				return err
			}
		}
	case actionRemoveEntryRow:
		if entryKey == "" {
			return errors.New("invalid REMOVE_ENTRY_ROW payload")
		}
		for _, env := range g.EnvironmentsByEnvParentID()[envParentID] {
			if !g.EnvPermissions(userID, env.ID)["write"] {
				return errEntryRemove
			}
			p := map[string]any{
				"envParentId":   envParentID,
				"environmentId": env.ID,
				"entryKey":      entryKey,
			}
			if err := s.envUpdate(accountID, actionRemoveEntry, p, now, requestClient, api, func(env map[string]any) {
				delete(asMap(env["variables"]), entryKey)
			}); err != nil {
				return err
			}
		}
	default:
		return errors.New("internal: unknown row action " + actionType)
	}
	return nil
}

// canUpdateEnvOrLocals mirrors CREATE_ENTRY_ROW's per-env check: real
// environments need env write permission; "envParentId|userId" locals keys go
// through canUpdateLocals.
func canUpdateEnvOrLocals(g coreproc.Graph, userID, envID string) bool {
	if env, ok := g[envID]; ok && env.Type == coreproc.TypeEnvironment {
		return g.EnvPermissions(userID, envID)["write"]
	}
	parts := strings.SplitN(envID, "|", 2)
	if len(parts) != 2 {
		return false
	}
	return g.CanUpdateLocals(userID, parts[0], parts[1])
}
