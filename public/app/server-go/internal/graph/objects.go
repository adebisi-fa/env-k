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
// Nested maps and slices are cloned too: the pre-action snapshot shares the
// original object, and several handlers mutate nested fields (processedAtById,
// localsUpdatedAtByUserId, environmentRoleIpsAllowed) in place.
func Replace(g map[string]*db.Object, id string) *db.Object {
	o := g[id]
	cp := *o
	body := make(map[string]any, len(o.Body)+1)
	for k, v := range o.Body {
		body[k] = cloneValue(v)
	}
	cp.Body = body
	return &cp
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, v := range x {
			out[k] = cloneValue(v)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = cloneValue(v)
		}
		return out
	}
	return v
}

// DeleteGraphObjects marks objects deleted, mirroring deleteGraphObjects: only
// deletedAt is stamped, not updatedAt. Deleting a server generated envkey also
// decrements the org's serverEnvkeyCount (getDeleteGraphObjectsProducer).
func DeleteGraphObjects(g map[string]*db.Object, ids []string, now int64) {
	deletedServerEnvkeys := int64(0)
	for _, id := range ids {
		o, ok := g[id]
		if !ok {
			continue
		}
		if bodyStr(o, "type") == "generatedEnvkey" &&
			bodyStr(o, "keyableParentType") == "server" {
			deletedServerEnvkeys++
		}
		next := Replace(g, id)
		deletedAt := now
		next.DeletedAt = &deletedAt
		g[id] = next
	}
	if deletedServerEnvkeys == 0 {
		return
	}
	for id, o := range g {
		if bodyStr(o, "type") != "org" {
			continue
		}
		org := Replace(g, id)
		org.Body["serverEnvkeyCount"] = bodyInt(org, "serverEnvkeyCount") - deletedServerEnvkeys
		org.Body["updatedAt"] = now
		org.UpdatedAt = now
		g[id] = org
		return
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
