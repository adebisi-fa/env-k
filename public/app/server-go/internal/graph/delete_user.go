package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// UserIsImmediatelyDeletable mirrors getUserIsImmediatelyDeletable: a pending
// invitee is always deletable; otherwise every device must be free of key
// material and signatures (local keys excluded).
func (c *Ctx) UserIsImmediatelyDeletable(userID string) bool {
	user := c.G[userID]
	if user == nil {
		return false
	}
	if bodyStr(user, "type") == "orgUser" && !bodyBool(user, "isCreator") &&
		!nonzero(user.Body["inviteAcceptedAt"]) {
		return true
	}
	if bodyStr(user, "type") == "cliUser" {
		return len(c.EncryptedByEnvironmentIDs(userID)) == 0 &&
			len(c.EncryptedByLocalIDs(userID)) == 0 &&
			len(c.SignedByIDs(userID, true)) == 0
	}
	for _, d := range GraphTypes(c.G)["orgUserDevices"] {
		if bodyStr(d, "userId") != userID || d.DeletedAt != nil {
			continue
		}
		id := bodyStr(d, "id")
		if len(c.EncryptedByEnvironmentIDs(id)) > 0 ||
			len(c.EncryptedByLocalIDs(id)) > 0 ||
			len(c.SignedByIDs(id, true)) > 0 {
			return false
		}
	}
	return true
}

// DeleteUsersItems mirrors getDeleteUsersWithTransactionItems's row cleanup: the
// users' token rows and their encrypted keys (plus locals index scopes).
func DeleteUsersItems(orgID string, userIDs []string) db.ObjectTransactionItems {
	items := db.ObjectTransactionItems{}
	for _, userID := range userIDs {
		items.SoftDeleteScopes = append(items.SoftDeleteScopes,
			db.Scope{Pkey: orgID + "|tokens", Scope: userID})
		items.HardDeleteScopes = append(items.HardDeleteScopes,
			db.Scope{Pkey: "encryptedKeys|" + orgID + "|" + userID, PkeyPrefix: true})
		items.HardDeleteSecondaryIndexScopes = append(items.HardDeleteSecondaryIndexScopes,
			"localOverrides|"+userID)
		items.HardDeleteTertiaryIndexScopes = append(items.HardDeleteTertiaryIndexScopes,
			"localOverrides|"+userID)
	}
	return items
}

// ExpandDeleteUserIDs mirrors getDeleteUsersWithTransactionItems' invitee
// expansion: deleting a user also deletes the pending/expired invitees they
// invited.
func ExpandDeleteUserIDs(g map[string]*db.Object, ids []string) []string {
	seen := map[string]bool{}
	var out []string
	var add func(string)
	add = func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
		for _, inv := range GraphTypes(g)["invites"] {
			if bodyStr(inv, "invitedByUserId") == id &&
				!nonzero(inv.Body["acceptedAt"]) && inv.DeletedAt == nil {
				add(bodyStr(inv, "inviteeId"))
			}
		}
	}
	for _, id := range ids {
		add(id)
	}
	return out
}

// DeleteUserGraph mirrors graph.deleteUser for the single-user case: drop
// associations, clear locals bookkeeping, then either delete outright or
// deactivate, adjusting the org counters.
func (c *Ctx) DeleteUserGraph(userID string, now int64) []string {
	target := c.G[userID]
	if target == nil {
		return nil
	}
	byType := GraphTypes(c.G)
	immediate := c.UserIsImmediatelyDeletable(userID)

	var deleteIDs []string
	var devices []*db.Object
	if bodyStr(target, "type") == "orgUser" {
		for _, d := range byType["orgUserDevices"] {
			if bodyStr(d, "userId") == userID {
				devices = append(devices, d)
			}
		}
	}
	localKeys := map[string]bool{}
	for _, lk := range byType["localKeys"] {
		if bodyStr(lk, "userId") == userID {
			localKeys[bodyStr(lk, "id")] = true
		}
	}
	for _, ge := range byType["generatedEnvkeys"] {
		if localKeys[bodyStr(ge, "keyableParentId")] {
			deleteIDs = append(deleteIDs, bodyStr(ge, "id"))
		}
	}
	for _, lk := range byType["localKeys"] {
		if localKeys[bodyStr(lk, "id")] {
			deleteIDs = append(deleteIDs, bodyStr(lk, "id"))
		}
	}
	for _, g := range byType["appUserGrants"] {
		if bodyStr(g, "userId") == userID {
			deleteIDs = append(deleteIDs, bodyStr(g, "id"))
		}
	}
	for _, m := range byType["groupMemberships"] {
		if bodyStr(m, "objectId") == userID {
			deleteIDs = append(deleteIDs, bodyStr(m, "id"))
		}
	}
	for _, ag := range byType["appGroupUsers"] {
		if bodyStr(ag, "userId") == userID {
			deleteIDs = append(deleteIDs, bodyStr(ag, "id"))
		}
	}
	if rk := activeRecoveryKeyForUser(c.G, userID); rk != nil {
		deleteIDs = append(deleteIDs, bodyStr(rk, "id"))
	}
	// unaccepted grants the user issued go away unconditionally (graph.ts
	// pendingOrExpiredGranterDeviceGrants). Accepted grants stay: the device's
	// trust chain still points at them.
	for _, dg := range byType["deviceGrants"] {
		if bodyStr(dg, "grantedByUserId") == userID && !nonzero(dg.Body["acceptedAt"]) {
			deleteIDs = append(deleteIDs, bodyStr(dg, "id"))
		}
	}

	// clear locals bookkeeping on env parents
	for _, group := range [][]*db.Object{byType["apps"], byType["blocks"]} {
		for _, ep := range group {
			localsUpdated, _ := ep.Body["localsUpdatedAtByUserId"].(map[string]any)
			localsEncrypted, _ := ep.Body["localsEncryptedBy"].(map[string]any)
			_, hasUpdated := localsUpdated[userID]
			_, hasEncrypted := localsEncrypted[userID]
			if !hasUpdated && !hasEncrypted {
				continue
			}
			next := Replace(c.G, bodyStr(ep, "id"))
			delete(next.Body["localsUpdatedAtByUserId"].(map[string]any), userID)
			delete(next.Body["localsEncryptedBy"].(map[string]any), userID)
			next.Body["updatedAt"] = now
			next.UpdatedAt = now
			c.G[bodyStr(ep, "id")] = next
		}
	}

	deviceLike, userCount := 0, 0
	if immediate {
		deleteIDs = append(deleteIDs, userID)
		if bodyStr(target, "type") == "cliUser" {
			deviceLike++
		} else {
			userCount++
			for _, d := range devices {
				deleteIDs = append(deleteIDs, bodyStr(d, "id"))
				deviceLike++
			}
		}
		// graph.ts also drops the user's invites and grants issued to them
		// when nothing still depends on their pubkey.
		inviteCount := 0
		for _, inv := range byType["invites"] {
			if bodyStr(inv, "inviteeId") == userID && !nonzero(inv.Body["acceptedAt"]) {
				deleteIDs = append(deleteIDs, bodyStr(inv, "id"))
				inviteCount++
			}
		}
		for _, dg := range byType["deviceGrants"] {
			if bodyStr(dg, "granteeId") == userID && !nonzero(dg.Body["acceptedAt"]) {
				deleteIDs = append(deleteIDs, bodyStr(dg, "id"))
				deviceLike++
			}
		}
		userCount += inviteCount
		deviceLike += inviteCount
	} else {
		next := Replace(c.G, userID)
		next.Body["deactivatedAt"] = now
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		c.G[userID] = next
		if bodyStr(target, "type") == "cliUser" {
			deviceLike++
		} else {
			userCount++
			for _, d := range devices {
				dn := Replace(c.G, bodyStr(d, "id"))
				dn.Body["deactivatedAt"] = now
				dn.Body["updatedAt"] = now
				dn.UpdatedAt = now
				c.G[bodyStr(d, "id")] = dn
				deviceLike++
			}
		}
	}

	// clear this user's device/generated-envkey ids from pending
	// rootPubkeyReplacements (graph.deleteUser); drop fully processed ones
	processedIDs := map[string]bool{}
	for _, d := range devices {
		processedIDs[bodyStr(d, "id")] = true
	}
	// generated envkeys built on the user's local keys
	for _, ge := range byType["generatedEnvkeys"] {
		if localKeys[bodyStr(ge, "keyableParentId")] {
			processedIDs[bodyStr(ge, "id")] = true
		}
	}
	for _, r := range byType["rootPubkeyReplacements"] {
		processed, _ := r.Body["processedAtById"].(map[string]any)
		changed := false
		for id := range processedIDs {
			if nonzero(processed[id]) {
				delete(processed, id)
				changed = true
			}
		}
		if !changed {
			continue
		}
		next := Replace(c.G, bodyStr(r, "id"))
		next.Body["processedAtById"] = processed
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		c.G[bodyStr(r, "id")] = next
		allDone := true
		for _, v := range processed {
			if !nonzero(v) {
				allDone = false
				break
			}
		}
		if allDone {
			deleteIDs = append(deleteIDs, bodyStr(r, "id"))
		}
	}

	DeleteGraphObjects(c.G, deleteIDs, now)

	if deviceLike > 0 || userCount > 0 {
		if orgObj := c.Org(); orgObj != nil {
			orgID := bodyStr(orgObj, "id")
			org := Replace(c.G, orgID)
			dd, _ := org.Body["deviceLikeCount"].(float64)
			au, _ := org.Body["activeUserOrInviteCount"].(float64)
			org.Body["deviceLikeCount"] = int64(dd) - int64(deviceLike)
			org.Body["activeUserOrInviteCount"] = int64(au) - int64(userCount)
			org.Body["updatedAt"] = now
			org.UpdatedAt = now
			c.G[orgID] = org
		}
	}
	return deleteIDs
}

// activeRecoveryKeyForUser is the loop-free lookup used here (also in recovery).
func activeRecoveryKeyForUser(g map[string]*db.Object, userID string) *db.Object {
	for _, rk := range GraphTypes(g)["recoveryKeys"] {
		if bodyStr(rk, "userId") == userID && rk.DeletedAt == nil {
			return rk
		}
	}
	return nil
}
