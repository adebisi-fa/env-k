// Package logactions wires the logs read actions (FETCH_LOGS and
// FETCH_DELETED_GRAPH) onto the graph-action engine, keeping the logs package
// free of a graphaction import so the write path can be used by the engine.
package logactions

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/logs"
)

// FetchLogs handles FETCH_LOGS.
var FetchLogs = graphaction.Handler{
	ResponseType:            "logs",
	SkipGraphUpdatedAtCheck: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		if !logs.CanFetchLogs(graph.NewCtx(g), c.UserID(), c.OrgID(), payload) {
			return api.Err("Unauthorized", 403)
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		response, err := logs.RunFetch(c, g, payload, now)
		if err != nil {
			return res, err
		}
		res.HandlerContext = map[string]any{"logsResponse": response}
		var targets struct {
			TargetIds []string `json:"targetIds"`
			UserIds   []string `json:"userIds"`
		}
		json.Unmarshal(payload, &targets)
		if n := len(targets.TargetIds) + len(targets.UserIds); n > 0 && n < 5 {
			res.LogTargets = append(targets.TargetIds, targets.UserIds...)
		}
		return res, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		return hc["logsResponse"]
	},
}

// FetchDeletedGraph handles FETCH_DELETED_GRAPH.
var FetchDeletedGraph = graphaction.Handler{
	ResponseType:            "deletedGraph",
	SkipGraphUpdatedAtCheck: true,
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var res graphaction.Result
		var p struct {
			StartsAt *int64 `json:"startsAt"`
			EndsAt   *int64 `json:"endsAt"`
		}
		if err := json.Unmarshal(payload, &p); err != nil {
			return res, api.Err("invalid payload", 400)
		}
		deleted, err := logs.DeletedGraph(c, g, p.StartsAt, p.EndsAt, now)
		if err != nil {
			return res, err
		}
		res.HandlerContext = map[string]any{"deletedGraphResponse": map[string]any{
			"type": "deletedGraph", "deletedGraph": deleted,
		}}
		return res, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		return hc["deletedGraphResponse"]
	},
}
