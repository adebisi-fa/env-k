package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// GetGraphTransactionItems diffs the previous org graph against the updated one
// and returns the rows to write, mirroring api/shared getGraphTransactionItems:
// objects whose updatedAt is this action's timestamp are puts, objects marked
// deleted are soft deletes (and win over a put of the same id).
func GetGraphTransactionItems(prev, next map[string]*db.Object, now int64) db.ObjectTransactionItems {
	var items db.ObjectTransactionItems
	toPut := map[string]*db.Object{}
	var toDelete []*db.Object

	for id, n := range next {
		if isDeleted(n) {
			cp := *n
			cp.UpdatedAt = now
			toDelete = append(toDelete, &cp)
			continue
		}
		if _, ok := prev[id]; !ok || n.UpdatedAt == now {
			toPut[id] = n
		}
	}

	for _, o := range toDelete {
		id, _ := o.Body["id"].(string)
		delete(toPut, id)
		items.SoftDeleteKeys = append(items.SoftDeleteKeys, db.DbKey{Pkey: o.Pkey, Skey: o.Skey})
	}

	for _, o := range toPut {
		items.Puts = append(items.Puts, db.Put{
			Pkey: o.Pkey, Skey: o.Skey, Body: o.Body, Data: o.Data,
			CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt, DeletedAt: o.DeletedAt,
			OrderIndex: o.OrderIndex, SecondaryIndex: o.SecondaryIndex,
			TertiaryIndex: o.TertiaryIndex,
		})
	}
	return items
}

// NumActiveDeviceLike counts the org's devices, invites, device grants and CLI
// keys — the org.deviceLikeCount the server recomputes after every graph action.
func NumActiveDeviceLike(g map[string]*db.Object, now int64) int {
	byType := GraphTypes(g)
	devices := 0
	for _, d := range byType["orgUserDevices"] {
		if !isDeleted(d) && bodyInt(d, "deactivatedAt") == 0 {
			devices++
		}
	}
	grants := 0
	for _, d := range byType["deviceGrants"] {
		if bodyInt(d, "acceptedAt") == 0 && bodyInt(d, "expiresAt") > now {
			grants++
		}
	}
	invites := 0
	for _, i := range byType["invites"] {
		if bodyInt(i, "acceptedAt") == 0 && bodyInt(i, "expiresAt") > now {
			invites++
		}
	}
	cliKeys := 0
	for _, u := range byType["cliUsers"] {
		if !isDeleted(u) && bodyInt(u, "deactivatedAt") == 0 {
			cliKeys++
		}
	}
	return devices + invites + grants + cliKeys
}

// NumActiveOrInvitedUsers is the org's activeUserOrInviteCount.
func NumActiveOrInvitedUsers(g map[string]*db.Object, now int64) int {
	byType := GraphTypes(g)
	users := 0
	for _, u := range byType["orgUsers"] {
		if isDeleted(u) || bodyInt(u, "deactivatedAt") != 0 {
			continue
		}
		if bodyInt(u, "inviteAcceptedAt") != 0 || bodyBool(u, "isCreator") {
			users++
		}
	}
	invites := 0
	for _, i := range byType["invites"] {
		if bodyInt(i, "acceptedAt") == 0 && bodyInt(i, "expiresAt") > now {
			invites++
		}
	}
	return users + invites
}

func bodyInt(o *db.Object, k string) int64 {
	switch v := o.Body[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}
