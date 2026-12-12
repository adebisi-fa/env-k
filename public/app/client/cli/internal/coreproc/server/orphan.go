package server

// CLEAR_ORPHANED_BLOBS parity (core/src/lib/client/blob.ts and
// handlers/envs.ts:1365-1405): drop decrypted env/changeset blobs and fetch
// timestamps the current user/device can no longer read.

import (
	"strings"

	"github.com/envkey/envkey/public/app/client/cli/internal/coreproc"
)

const actionClearOrphanedBlobs = "envkey/client/CLEAR_ORPHANED_BLOBS"

func pathMap(root map[string]any, keys ...string) map[string]any {
	current := root
	for _, key := range keys {
		if current == nil {
			return nil
		}
		current = asMap(current[key])
	}
	return current
}

func hasAnyKey(entry map[string]any, keys ...string) bool {
	for _, key := range keys {
		if entry[key] != nil {
			return true
		}
	}
	return false
}

func (s *stateStore) clearOrphanedBlobPaths(accountID, userID, deviceID string) [][]string {
	acct := s.accountStates[accountID]
	if acct == nil {
		return nil
	}
	rawGraph := s.graph(accountID)
	graph, err := graphForAuthz(rawGraph)
	if err != nil {
		return nil
	}

	envsFetchedAt := asMap(acct["envsFetchedAt"])
	changesetsFetchedAt := asMap(acct["changesetsFetchedAt"])
	parentIDs := []string{}
	for id := range envsFetchedAt {
		parentIDs = append(parentIDs, id)
	}
	for id := range changesetsFetchedAt {
		if _, ok := envsFetchedAt[id]; !ok {
			parentIDs = append(parentIDs, id)
		}
	}

	scope := coreproc.OrgAccessScope{
		UserIDs:      coreproc.NewIDsScope(userID),
		DeviceIDs:    coreproc.NewIDsScope(deviceID),
		EnvParentIDs: coreproc.NewIDsScope(parentIDs...),
	}
	current := graph.CurrentEncryptedKeys(scope, nowMillis(), true)
	deviceKeys := pathMap(asMap(current["users"]), userID, deviceID)

	envEntry := func(envParentID, environmentID string) map[string]any {
		return pathMap(deviceKeys, envParentID, "environments", environmentID)
	}
	localsEntry := func(envParentID, localsUserID string) map[string]any {
		return pathMap(deviceKeys, envParentID, "locals", localsUserID)
	}

	var paths [][]string
	for composite := range asMap(acct["envs"]) {
		environmentID, _, _ := parseConfigComposite(composite)
		if environmentID == "" {
			continue
		}
		if _, ok := rawGraph[environmentID]; ok {
			env := asMap(rawGraph[environmentID])
			entry := envEntry(asString(env["envParentId"]), environmentID)
			if !hasAnyKey(entry, "env", "meta", "inherits") {
				paths = append(paths, []string{"envs", composite})
			}
			continue
		}
		parts := strings.SplitN(environmentID, "|", 2)
		parentID := parts[0]
		localsUserID := ""
		if len(parts) > 1 {
			localsUserID = parts[1]
		}
		if _, ok := rawGraph[parentID]; ok {
			entry := localsEntry(parentID, localsUserID)
			if !hasAnyKey(entry, "env") {
				paths = append(paths, []string{"envs", composite})
			}
		} else {
			paths = append(paths, []string{"envs", composite})
		}
	}

	for envParentID := range envsFetchedAt {
		if _, ok := rawGraph[envParentID]; ok {
			if pathMap(deviceKeys, envParentID) == nil {
				paths = append(paths, []string{"envsFetchedAt", envParentID})
			}
		} else {
			paths = append(paths, []string{"envsFetchedAt", envParentID})
		}
	}

	for environmentID := range asMap(acct["changesets"]) {
		if _, ok := rawGraph[environmentID]; ok {
			env := asMap(rawGraph[environmentID])
			entry := envEntry(asString(env["envParentId"]), environmentID)
			if !hasAnyKey(entry, "changesets") {
				paths = append(paths, []string{"changesets", environmentID})
			}
			continue
		}
		parts := strings.SplitN(environmentID, "|", 2)
		parentID := parts[0]
		localsUserID := ""
		if len(parts) > 1 {
			localsUserID = parts[1]
		}
		if _, ok := rawGraph[parentID]; ok {
			if !hasAnyKey(localsEntry(parentID, localsUserID), "env") {
				paths = append(paths, []string{"changesets", environmentID})
			}
		} else {
			paths = append(paths, []string{"changesets", environmentID})
		}
	}

	for envParentID := range changesetsFetchedAt {
		if _, ok := rawGraph[envParentID]; ok {
			if pathMap(deviceKeys, envParentID) == nil {
				paths = append(paths, []string{"changesetsFetchedAt", envParentID})
			}
		} else {
			paths = append(paths, []string{"changesetsFetchedAt", envParentID})
		}
	}
	return paths
}

// clearOrphanedBlobs applies the path list to account state.
func (s *stateStore) clearOrphanedBlobs(accountID string) [][]string {
	_, userID, _, deviceID, _ := s.authIDs(accountID)
	paths := s.clearOrphanedBlobPaths(accountID, userID, deviceID)
	acct := s.accountStates[accountID]
	if acct == nil {
		return paths
	}
	for _, path := range paths {
		if len(path) != 2 {
			continue
		}
		delete(asMap(acct[path[0]]), path[1])
	}
	return paths
}
