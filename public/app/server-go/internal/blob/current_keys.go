package blob

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
)

// keySet is users → devices → env parents → path keys (a present path means the
// caller's device should have that encrypted key).
// KeySet is users -> devices -> env parents -> key paths.
type KeySet map[string]map[string]map[string]map[string]bool

func deviceIDsForUser(g map[string]*db.Object, userID string, now int64) []string {
	if u := g[userID]; u != nil {
		if t, _ := u.Body["type"].(string); t == "cliUser" {
			if bodyNumOf(u, "deactivatedAt") != 0 {
				return nil
			}
			return []string{"cli"}
		}
	}
	byType := graph.GraphTypes(g)
	var ids []string
	for _, d := range byType["orgUserDevices"] {
		if bodyStrOf(d, "userId") != userID || d.DeletedAt != nil ||
			bodyNumOf(d, "deactivatedAt") != 0 {
			continue
		}
		ids = append(ids, bodyStrOf(d, "id"))
	}
	for _, inv := range byType["invites"] {
		if bodyStrOf(inv, "inviteeId") == userID && inv.DeletedAt == nil &&
			bodyNumOf(inv, "acceptedAt") == 0 && now < bodyNumOf(inv, "expiresAt") {
			ids = append(ids, bodyStrOf(inv, "id"))
		}
	}
	for _, dg := range byType["deviceGrants"] {
		if bodyStrOf(dg, "granteeId") == userID && dg.DeletedAt == nil &&
			bodyNumOf(dg, "acceptedAt") == 0 && now < bodyNumOf(dg, "expiresAt") {
			ids = append(ids, bodyStrOf(dg, "id"))
		}
	}
	for _, rk := range byType["recoveryKeys"] {
		if bodyStrOf(rk, "userId") == userID && rk.DeletedAt == nil &&
			bodyNumOf(rk, "redeemedAt") == 0 {
			ids = append(ids, bodyStrOf(rk, "id"))
			break
		}
	}
	return ids
}

func bodyNumOf(o *db.Object, k string) int64 {
	switch v := o.Body[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

// CurrentKeys is a focused port of getCurrentEncryptedKeys for user scopes
// (userIds set, envParentIds/environmentIds/keyableParentIds "all"): the env,
// locals, and changeset key paths each user's devices should hold.
func CurrentKeys(g map[string]*db.Object, orgID string, userIDs []string, now int64) KeySet {
	_ = orgID
	active := graph.ActiveGraph(g)
	ctx := graph.NewCtx(active)
	envs := graph.GraphTypes(active)["environments"]
	parents := append(graph.GraphTypes(active)["apps"], graph.GraphTypes(active)["blocks"]...)

	out := KeySet{}
	for _, userID := range userIDs {
		devices := deviceIDsForUser(active, userID, now)
		if len(devices) == 0 {
			continue
		}
		users := out[userID]
		if users == nil {
			users = map[string]map[string]map[string]bool{}
			out[userID] = users
		}
		for _, deviceID := range devices {
			byParent := users[deviceID]
			if byParent == nil {
				byParent = map[string]map[string]bool{}
				users[deviceID] = byParent
			}
			get := func(parentID string) map[string]bool {
				m := byParent[parentID]
				if m == nil {
					m = map[string]bool{}
					byParent[parentID] = m
				}
				return m
			}
			for _, env := range envs {
				envID := bodyStrOf(env, "id")
				if !nonzero(env.Body["envUpdatedAt"]) {
					continue
				}
				perms := ctx.EnvironmentPermissions(envID, userID)
				m := get(bodyStrOf(env, "envParentId"))
				if perms["read"] {
					m["env:"+envID] = true
					m["inhOverrides:"+envID] = true
				}
				if perms["read_meta"] {
					m["meta:"+envID] = true
				}
				if perms["read_inherits"] {
					m["inherits:"+envID] = true
				}
				if perms["read_history"] {
					m["changesets:"+envID] = true
				}
			}
			rolePerms := ctx.OrgPermissions(bodyStrOf(active[userID], "orgRoleId"))
			for _, parent := range parents {
				parentID := bodyStrOf(parent, "id")
				localsUpdated, _ := parent.Body["localsUpdatedAtByUserId"].(map[string]any)
				m := get(parentID)
				isBlock := bodyStrOf(parent, "type") == "block"
				parentPerms := ctx.EnvParentPermissions(parentID, userID)
				for localsUserID, ts := range localsUpdated {
					if !nonzero(ts) {
						continue
					}
					canRead := (isBlock && rolePerms["blocks_read_all"]) ||
						parentPerms["app_read_user_locals"] ||
						(userID == localsUserID && parentPerms["app_read_own_locals"])
					if !canRead {
						continue
					}
					m["locals:"+localsUserID+":env"] = true
					m["locals:"+localsUserID+":meta"] = true
					m["locals:"+localsUserID+":changesets"] = true
				}
			}
		}
	}
	return out
}

func nonzero(v any) bool {
	switch n := v.(type) {
	case float64:
		return n != 0
	case int64:
		return n != 0
	}
	return false
}

// DiffKeys returns the hard-delete scopes for key paths present in before but
// gone from after (keySetDifference + getDeleteEncryptedKeysTransactionItems).
func DiffKeys(orgID string, before, after KeySet) db.ObjectTransactionItems {
	var items db.ObjectTransactionItems
	for userID, devices := range before {
		for deviceID, parents := range devices {
			pkey := UserEncryptedKeyPkey(orgID, userID, deviceID)
			for parentID, paths := range parents {
				for path := range paths {
					if after[userID][deviceID][parentID][path] {
						continue
					}
					for _, scope := range scopesForPath(parentID, path) {
						items.HardDeleteScopes = append(items.HardDeleteScopes,
							db.Scope{Pkey: pkey, Scope: scope})
					}
				}
			}
		}
	}
	return items
}

// scopesForPath maps one key path to the skey prefixes covering its rows.
func scopesForPath(parentID, path string) []string {
	switch {
	case len(path) > 4 && path[:4] == "env:":
		id := path[4:]
		return []string{
			"env|" + parentID + "|" + id + "|env",
			"env|" + parentID + "|" + id + "|env|inheritanceOverrides",
		}
	case len(path) > 5 && path[:5] == "meta:":
		return []string{"env|" + parentID + "|" + path[5:] + "|meta"}
	case len(path) > 9 && path[:9] == "inherits:":
		return []string{"env|" + parentID + "|" + path[9:] + "|inherits"}
	case len(path) > 11 && path[:11] == "changesets:":
		return []string{"changeset|" + parentID + "|" + path[11:]}
	case len(path) > 12 && path[:12] == "inhOverrides":
		id := path[13:]
		return []string{"env|" + parentID + "|" + id + "|env|inheritanceOverrides"}
	case len(path) > 7 && path[:7] == "locals:":
		rest := path[7:]
		for i := 0; i < len(rest); i++ {
			if rest[i] == ':' {
				localsUser, part := rest[:i], rest[i+1:]
				localEnvID := parentID + "|" + localsUser
				switch part {
				case "env":
					return []string{"env|" + parentID + "|" + localEnvID + "|env|localOverrides"}
				case "meta":
					return []string{"env|" + parentID + "|" + localEnvID + "|meta|localOverrides"}
				case "changesets":
					return []string{"changeset|" + parentID + "|" + localEnvID}
				}
			}
		}
	}
	return nil
}
