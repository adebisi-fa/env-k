// Package graphaction runs graph actions: the mutations a client sends as
// BULK_GRAPH_ACTION, applied to a freshly loaded org graph and answered with the
// RFC 6902 diff of the caller's user graph.
package graphaction

import (
	"encoding/json"
	"strings"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graph"
	"github.com/envkey/envkey/public/app/server/internal/jsonpatch"
	"github.com/envkey/envkey/public/app/server/internal/logs"
)

// ActionPrefix is the wire namespace of API actions.
const actionPrefix = "envkey/api/"

// SubAction is one graph action: its own type, payload and graphUpdatedAt.
type SubAction struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Meta    struct {
		GraphUpdatedAt int64  `json:"graphUpdatedAt"`
		LoggableType   string `json:"loggableType"`
		LoggableType2  string `json:"loggableType2"`
	} `json:"meta"`
}

// Handler is a ported graph action. Authorize rejects with an api.Err when the
// caller may not perform the action. Update applies it to the org graph: it must
// replace every object it changes (never edit one in place) so the diff against
// the pre-action snapshot can see the change, and set UpdatedAt to now.
type Handler struct {
	SkipGraphUpdatedAtCheck bool
	// RbacUpdate mirrors apiActionConfig.rbacUpdate: the action rewrites
	// permissions, so the org's rbacUpdatedAt moves with the change.
	RbacUpdate bool
	// SkipLock mirrors nonLockingGraphUpdatedAtCheck: read-only hot actions
	// compare against the already-loaded org instead of taking FOR UPDATE.
	SkipLock bool
	// ClearOrphanedLocals mirrors shouldClearOrphanedLocals: drop local-override
	// entries from users who lost read access during the action.
	ClearOrphanedLocals bool
	Authorize           func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error
	// Update applies the action to the org graph and returns any rows it needs to
	// write that are not graph objects (the graph diff covers the objects) plus
	// the handler context the Response builder may need.
	Update func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (Result, error)
	// ResponseType is the logged response type (default graphDiffs).
	ResponseType string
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
	// LogTargets mirrors handler.ts logTargetIds; nil falls back to the
	// generic changed-id derivation.
	LogTargets []string
	// UpdatedGeneratedEnvkeyIDs mirrors graphHandlerResult.updatedGeneratedEnvkeyIds:
	// stamp blobsUpdatedAt/updatedAt and notify their envkey sockets.
	UpdatedGeneratedEnvkeyIDs []string
	// ClearEnvkeySockets mirrors graphHandlerResult.clearEnvkeySockets.
	ClearEnvkeySockets []api.EnvkeySocketClear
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
	rbacUpdate := false
	var updatedEnvkeyIDs []string
	updatedEnvkeySeen := map[string]bool{}
	var clearEnvkeySockets []api.EnvkeySocketClear

	// handler.ts only takes the locking re-read for a bulk action or an
	// orgAction; single reads compare against the org loaded during auth, and
	// FETCH_ENVS opts out entirely (nonLockingGraphUpdatedAtCheck).
	isBulk := c.Action.Type == actionPrefix+"BULK_GRAPH_ACTION"
	needsLock := false
	for _, sub := range subs {
		h := routes[strings.TrimPrefix(sub.Type, actionPrefix)]
		if h.SkipLock {
			continue
		}
		if isBulk || sub.Meta.LoggableType == "orgAction" {
			needsLock = true
			break
		}
	}
	lockedUpdatedAt := graphUpdatedAt(c)
	if needsLock {
		var err error
		lockedUpdatedAt, err = graph.GetLockedOrgGraphUpdatedAt(c.Ctx, c.Tx, c.OrgID())
		if err != nil {
			return nil, items, err
		}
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
		rbacUpdate = rbacUpdate || h.RbacUpdate
		if h.Authorize != nil {
			if err := h.Authorize(c, sub.Payload, g); err != nil {
				return nil, items, err
			}
		}
		beforeSub := make(map[string]*db.Object, len(g))
		for id, o := range g {
			beforeSub[id] = o
		}
		res, err := h.Update(c, sub.Payload, g, c.Now)
		if err != nil {
			return nil, items, err
		}
		for _, id := range res.UpdatedGeneratedEnvkeyIDs {
			if id != "" && !updatedEnvkeySeen[id] {
				updatedEnvkeySeen[id] = true
				updatedEnvkeyIDs = append(updatedEnvkeyIDs, id)
			}
		}
		clearEnvkeySockets = append(clearEnvkeySockets, res.ClearEnvkeySockets...)
		if h.ClearOrphanedLocals {
			res.Items = db.Merge(res.Items, graph.NewCtx(g).ClearOrphanedLocals(c.Now))
		}
		envItems, err := applyEnvParams(c, strings.TrimPrefix(sub.Type, actionPrefix), sub.Payload, g, c.Now)
		if err != nil {
			return nil, items, err
		}
		res.Items = db.Merge(res.Items, envItems)
		if c.Action.Type == "envkey/api/BULK_GRAPH_ACTION" ||
			subLoggableType(c, sub) == "orgAction" {
			c.SocketActionTypes = append(c.SocketActionTypes, sub.Type)
		}
		if c.Auth != nil && c.TransactionID != "" {
			targets := res.LogTargets
			if targets == nil {
				targets = logs.ChangedIDs(res.Items)
				targets = append(targets, graphChangedIDs(beforeSub, g)...)
			}
			if created, ok := res.HandlerContext["createdId"].(string); ok && created != "" {
				targets = append(targets, created)
			}
			loggable3 := ""
			if actionName := strings.TrimPrefix(sub.Type, actionPrefix); actionName == "FETCH_ENVS" {
				loggable3 = "fetchEnvsAction"
			}
			respType := h.ResponseType
			if respType == "" {
				respType = "graphDiffs"
			}
			c.LogStatements = append(c.LogStatements, logs.Statements(logs.Params{
				C:             c,
				ActionType:    sub.Type,
				LoggableType:  subLoggableType(c, sub),
				LoggableType2: subLoggableType2(c, sub),
				LoggableType3: loggable3,
				ResponseType:  respType,
				OrgID:         c.OrgID(),
				ActorID:       c.UserID(),
				DeviceID:      subLogDeviceID(c, res),
				TargetIDs:     targets,
			})...)
		}
		items = db.Merge(items, res.Items)
		if len(subs) == 1 {
			handlerCtx = res.HandlerContext
			response = h.Response
		}
	}

	// handler.ts stamps blobsUpdatedAt/updatedAt on updated generated envkeys
	// before diffing the graph.
	stampUpdatedGeneratedEnvkeys(g, updatedEnvkeyIDs, c.Now)
	c.UpdatedGeneratedEnvkeyIDs = append(c.UpdatedGeneratedEnvkeyIDs, updatedEnvkeyIDs...)
	c.ClearEnvkeySockets = append(c.ClearEnvkeySockets, clearEnvkeySockets...)

	graphItems := graph.GetGraphTransactionItems(prev, g, c.Now)
	items = db.Merge(items, graphItems)
	// hasGraphTransactionItems: env-key/blob rows are not graph changes and
	// must not bump graphUpdatedAt
	changed := len(graphItems.Puts) > 0 || len(graphItems.SoftDeleteKeys) > 0 ||
		len(graphItems.Updates) > 0

	userGraph := ApiUserGraph(c, prev)
	graphUpdatedAt := graphUpdatedAt(c)

	if changed {
		graphUpdatedAt = c.Now
		updatedOrg := refreshOrg(c, g, c.Now, rbacUpdate)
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

// stampUpdatedGeneratedEnvkeys mirrors handler.ts's updatedGeneratedEnvkeyIds
// block: bump blobsUpdatedAt/updatedAt on each named generated envkey.
func stampUpdatedGeneratedEnvkeys(g map[string]*db.Object, ids []string, now int64) {
	for _, id := range ids {
		if g[id] == nil {
			continue
		}
		next := graph.Replace(g, id)
		next.Body["blobsUpdatedAt"] = now
		next.Body["updatedAt"] = now
		next.UpdatedAt = now
		g[id] = next
	}
}

// EnvParamsApplier is installed by the blob package (it owns the env-param
// types and cannot be imported here without a cycle). It applies the generic
// handler.ts env-params block for any graph action whose payload carries
// keys/blobs; the blob package skips the actions that handle them themselves.
var EnvParamsApplier func(c *api.Context, actionType string, payload json.RawMessage,
	g map[string]*db.Object, now int64) (db.ObjectTransactionItems, error)

func applyEnvParams(c *api.Context, actionType string, payload json.RawMessage,
	g map[string]*db.Object, now int64) (db.ObjectTransactionItems, error) {
	if c.Auth == nil || EnvParamsApplier == nil {
		return db.ObjectTransactionItems{}, nil
	}
	return EnvParamsApplier(c, actionType, payload, g, now)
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
func refreshOrg(c *api.Context, g map[string]*db.Object, now int64, rbacUpdate bool) *db.Object {
	org := g[c.OrgID()]
	next := *org
	body := make(map[string]any, len(org.Body)+4)
	for k, v := range org.Body {
		body[k] = v
	}
	body["deviceLikeCount"] = graph.NumActiveDeviceLike(g, now)
	body["activeUserOrInviteCount"] = graph.NumActiveOrInvitedUsers(g, now)
	body["graphUpdatedAt"] = now
	if rbacUpdate {
		body["rbacUpdatedAt"] = now
	}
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

// subLoggableType is the per-sub-action meta field (bulk envelopes carry one
// meta per sub-action); the top-level meta is the fallback.
// subLogDeviceID is the auth device, except for the accept/redeem flows where
// handler.ts logs the newly created device id (handlerContext.orgUserDevice).
// graphChangedIDs lists ids whose graph object was added, removed or replaced
// between two snapshots (handlers always replace objects instead of editing).
func graphChangedIDs(before, after map[string]*db.Object) []string {
	var ids []string
	for id, o := range after {
		if prev := before[id]; prev == nil || prev != o {
			ids = append(ids, id)
		}
	}
	for id := range before {
		if after[id] == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func subLogDeviceID(c *api.Context, res Result) string {
	if id, ok := res.HandlerContext["deviceId"].(string); ok && id != "" {
		return id
	}
	// handler.ts logs invite/grant/recovery-key deviceId fields, not the auth
	// object ids used elsewhere (userGraphDeviceId)
	field := func(o *db.Object) string {
		if o == nil {
			return ""
		}
		id, _ := o.Body["deviceId"].(string)
		return id
	}
	switch c.Auth.Type {
	case "inviteAuthContext":
		if id := field(c.Auth.Invite); id != "" {
			return id
		}
	case "deviceGrantAuthContext":
		if id := field(c.Auth.DeviceGrant); id != "" {
			return id
		}
	case "recoveryKeyAuthContext":
		if id := field(c.Auth.RecoveryKey); id != "" {
			return id
		}
	}
	return c.Auth.DeviceID()
}

func subLoggableType(c *api.Context, sub SubAction) string {
	if sub.Meta.LoggableType != "" {
		return sub.Meta.LoggableType
	}
	return c.Action.Meta.LoggableType
}

func subLoggableType2(c *api.Context, sub SubAction) string {
	if sub.Meta.LoggableType2 != "" {
		return sub.Meta.LoggableType2
	}
	return c.Action.Meta.LoggableType2
}
