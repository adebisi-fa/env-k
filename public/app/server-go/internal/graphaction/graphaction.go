// Package graphaction runs graph actions: the mutations a client sends as
// BULK_GRAPH_ACTION, applied to a freshly loaded org graph and answered with the
// RFC 6902 diff of the caller's user graph.
package graphaction

import (
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/jsonpatch"
	"github.com/envkey/envkey/public/app/server-go/internal/logs"
)

// ActionPrefix is the wire namespace of API actions.
const actionPrefix = "envkey/api/"

// SubAction is one graph action: its own type, payload and graphUpdatedAt.
type SubAction struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Meta    struct {
		GraphUpdatedAt int64 `json:"graphUpdatedAt"`
	} `json:"meta"`
}

// Handler is a ported graph action. Authorize rejects with an api.Err when the
// caller may not perform the action. Update applies it to the org graph: it must
// replace every object it changes (never edit one in place) so the diff against
// the pre-action snapshot can see the change, and set UpdatedAt to now.
type Handler struct {
	SkipGraphUpdatedAtCheck bool
	Authorize               func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error
	// Update applies the action to the org graph and returns any rows it needs to
	// write that are not graph objects (the graph diff covers the objects) plus
	// the handler context the Response builder may need.
	Update func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (Result, error)
	// Response, when set, replaces the default graphDiffs response for a single
	// (non-bulk) action: the session response of ACCEPT_DEVICE_GRANT, the
	// loadedDeviceGrant response of LOAD_DEVICE_GRANT.
	Response func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any
}

// Result is what a graph action's Update returns: non-graph rows plus anything
// the Response builder needs that is not derivable from the graph (a fresh
// random token, say).
type Result struct {
	Items          db.ObjectTransactionItems
	HandlerContext map[string]any
}

// Bulk serves BULK_GRAPH_ACTION over the given graph-action routes.
func Bulk(routes map[string]Handler) api.Handler {
	return func(c *api.Context) (any, db.ObjectTransactionItems, error) {
		var subs []SubAction
		if err := json.Unmarshal(c.Action.Payload, &subs); err != nil {
			return nil, db.ObjectTransactionItems{}, api.Err("invalid payload", 400)
		}
		return run(c, routes, subs)
	}
}

// Single serves one graph action sent on its own (the client batches most of them,
// but a few flows send a single action).
func Single(routes map[string]Handler) api.Handler {
	return func(c *api.Context) (any, db.ObjectTransactionItems, error) {
		sub := SubAction{Type: c.Action.Type, Payload: c.Action.Payload}
		sub.Meta.GraphUpdatedAt = c.Action.Meta.GraphUpdatedAt
		return run(c, routes, []SubAction{sub})
	}
}

func run(c *api.Context, routes map[string]Handler, subs []SubAction) (any, db.ObjectTransactionItems, error) {
	var items db.ObjectTransactionItems
	var handlerCtx map[string]any
	var response func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any

	// lock the org row (handler.ts's locking read) and compare each sub-action's
	// graphUpdatedAt against it: a concurrent writer either commits first (this
	// caller then gets 400 and nothing is written) or waits here.
	lockedUpdatedAt, err := graph.GetLockedOrgGraphUpdatedAt(c.Ctx, c.Tx, c.OrgID())
	if err != nil {
		return nil, items, err
	}
	for _, sub := range subs {
		h, ok := routes[strings.TrimPrefix(sub.Type, actionPrefix)]
		if !ok {
			return nil, items, api.Err("no handler supplied", 500)
		}
		if h.SkipGraphUpdatedAtCheck {
			continue
		}
		if sub.Meta.GraphUpdatedAt != lockedUpdatedAt {
			return nil, items, api.Err("client graph outdated", 400)
		}
	}

	// ponytail: graphScopes are ignored, so the whole org graph is loaded every
	// time. Port the scoped queries when the load shows up in profiles.
	g, err := graph.GetOrgGraph(c.Ctx, c.Tx, c.OrgID())
	if err != nil {
		return nil, items, err
	}
	prev := make(map[string]*db.Object, len(g))
	for id, o := range g {
		prev[id] = o
	}
	c.Prev = prev

	for _, sub := range subs {
		h := routes[strings.TrimPrefix(sub.Type, actionPrefix)]
		if h.Authorize != nil {
			if err := h.Authorize(c, sub.Payload, g); err != nil {
				return nil, items, err
			}
		}
		res, err := h.Update(c, sub.Payload, g, c.Now)
		if err != nil {
			return nil, items, err
		}
		if c.Auth != nil && c.TransactionID != "" {
			targets := logs.ChangedIDs(res.Items)
			if created, ok := res.HandlerContext["createdId"].(string); ok && created != "" {
				targets = append(targets, created)
			}
			c.LogStatements = append(c.LogStatements, logs.Statements(logs.Params{
				C:             c,
				ActionType:    sub.Type,
				LoggableType:  c.Action.Meta.LoggableType,
				LoggableType2: c.Action.Meta.LoggableType2,
				ResponseType:  "graphDiffs",
				OrgID:         c.OrgID(),
				ActorID:       c.UserID(),
				DeviceID:      c.Auth.DeviceID(),
				TargetIDs:     targets,
			})...)
		}
		items = db.Merge(items, res.Items)
		if len(subs) == 1 {
			handlerCtx = res.HandlerContext
			response = h.Response
		}
	}

	graphItems := graph.GetGraphTransactionItems(prev, g, c.Now)
	items = db.Merge(items, graphItems)
	changed := len(items.Puts) > 0 || len(items.SoftDeleteKeys) > 0 || len(items.Updates) > 0

	userGraph := ApiUserGraph(c, prev)
	graphUpdatedAt := graphUpdatedAt(c)

	if changed {
		graphUpdatedAt = c.Now
		updatedOrg := refreshOrg(c, g, c.Now)
		items.Updates = append(items.Updates, db.KeyUpdate{
			Key: db.DbKey{Pkey: updatedOrg.Pkey, Skey: updatedOrg.Skey},
			Obj: toPut(updatedOrg),
		})
	}

	if response != nil {
		return response(c, g, handlerCtx, ApiUserGraph(c, g), graphUpdatedAt, c.Now), items, nil
	}

	diffs := []jsonpatch.Op{}
	if changed {
		diffs = jsonpatch.CreatePatch(userGraph, ApiUserGraph(c, g))
	}

	return map[string]any{
		"type":           "graphDiffs",
		"diffs":          diffs,
		"graphUpdatedAt": graphUpdatedAt,
		"timestamp":      c.Now,
	}, items, nil
}

func graphUpdatedAt(c *api.Context) int64 {
	switch v := c.Auth.Org.Body["graphUpdatedAt"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	}
	return 0
}

// refreshOrg rewrites the org's derived counters, as the server does after every
// graph update, and puts the new object back in the graph.
func refreshOrg(c *api.Context, g map[string]*db.Object, now int64) *db.Object {
	org := g[c.OrgID()]
	next := *org
	body := make(map[string]any, len(org.Body)+4)
	for k, v := range org.Body {
		body[k] = v
	}
	body["deviceLikeCount"] = graph.NumActiveDeviceLike(g, now)
	body["activeUserOrInviteCount"] = graph.NumActiveOrInvitedUsers(g, now)
	body["graphUpdatedAt"] = now
	body["updatedAt"] = now
	next.Body = body
	next.UpdatedAt = now
	g[c.OrgID()] = &next
	return &next
}

func toPut(o *db.Object) db.Put {
	return db.Put{
		Pkey: o.Pkey, Skey: o.Skey, Body: o.Body, Data: o.Data,
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt, DeletedAt: o.DeletedAt,
		OrderIndex: o.OrderIndex, SecondaryIndex: o.SecondaryIndex,
		TertiaryIndex: o.TertiaryIndex,
	}
}

// ApiUserGraph builds the caller's permitted view of the graph (getApiUserGraph).
func ApiUserGraph(c *api.Context, g map[string]*db.Object) map[string]map[string]any {
	license := map[string]any{}
	raw, _ := json.Marshal(auth.CommunityLicense(c.Env.NodeEnv))
	json.Unmarshal(raw, &license)
	return graph.GetApiUserGraph(g, c.OrgID(), c.UserID(), c.Auth.DeviceID(), license)
}
