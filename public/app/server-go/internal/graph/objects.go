package graph

import (
	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// Put adds a new graph object under its graph key. Handlers must use this (or
// replace an object wholesale) rather than edit one in place, so the diff against
// the pre-action snapshot sees the change.
func Put(g map[string]*db.Object, key db.DbKey, body map[string]any, now int64) {
	o := &db.Object{Pkey: key.Pkey, Skey: key.Skey, Body: body,
		CreatedAt: now, UpdatedAt: now}
	if key.SecondaryIndex != "" {
		o.SecondaryIndex = &key.SecondaryIndex
	}
	id, _ := body["id"].(string)
	g[id] = o
}

// Replace returns a copy of an object for a handler to modify and put back.
func Replace(g map[string]*db.Object, id string) *db.Object {
	o := g[id]
	cp := *o
	body := make(map[string]any, len(o.Body)+1)
	for k, v := range o.Body {
		body[k] = v
	}
	cp.Body = body
	return &cp
}

// DeleteGraphObjects marks objects deleted, mirroring deleteGraphObjects: only
// deletedAt is stamped, not updatedAt.
func DeleteGraphObjects(g map[string]*db.Object, ids []string, now int64) {
	for _, id := range ids {
		if _, ok := g[id]; !ok {
			continue
		}
		next := Replace(g, id)
		deletedAt := now
		next.DeletedAt = &deletedAt
		g[id] = next
	}
}

// ExpiredDeviceGrantsByGrantee groups the unaccepted device grants past their
// expiry by grantee (getExpiredDeviceGrantsByGranteeId).
func ExpiredDeviceGrantsByGrantee(g map[string]*db.Object, now int64) map[string][]*db.Object {
	out := map[string][]*db.Object{}
	for _, dg := range GraphTypes(g)["deviceGrants"] {
		if bodyInt(dg, "acceptedAt") != 0 || now <= bodyInt(dg, "expiresAt") {
			continue
		}
		grantee, _ := dg.Body["granteeId"].(string)
		out[grantee] = append(out[grantee], dg)
	}
	return out
}
