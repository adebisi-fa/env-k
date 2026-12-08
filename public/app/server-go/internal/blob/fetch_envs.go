package blob

import (
	"encoding/json"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
)

type fetchEnvsPayload struct {
	ByEnvParentId map[string]struct {
		Envs             bool
		Changesets       bool
		ChangesetOptions *struct {
			CreatedAfter int64
		}
	}
	KeysOnly bool
}

// FetchEnvs is FETCH_ENVS: a no-op graph action whose response is the caller's
// encrypted env keys/blobs (and changesets) for the requested env parents.
var FetchEnvs = graphaction.Handler{
	SkipLock: true,
	Authorize: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object) error {
		var p fetchEnvsPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return api.Err("invalid payload", 400)
		}
		ug := graphaction.ApiUserGraph(c, g)
		for envParentID := range p.ByEnvParentId {
			if ug[envParentID] == nil {
				return api.Err("Unauthorized", 403)
			}
		}
		return nil
	},
	Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
		var p fetchEnvsPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return graphaction.Result{}, api.Err("invalid payload", 400)
		}
		var envIds, csIds []string
		createdAfter := map[string]int64{}
		for id, params := range p.ByEnvParentId {
			if params.Envs {
				envIds = append(envIds, id)
			}
			if params.Changesets {
				csIds = append(csIds, id)
				if params.ChangesetOptions != nil {
					createdAfter[id] = params.ChangesetOptions.CreatedAfter
				}
			}
		}

		var he, hc *HandlerEnvs
		if len(envIds) > 0 {
			he = &HandlerEnvs{Scopes: handlerScopes(g, envIds, "env", nil), KeysOnly: p.KeysOnly}
		}
		if len(csIds) > 0 {
			hc = &HandlerEnvs{Scopes: handlerScopes(g, csIds, "changeset", createdAfter), KeysOnly: p.KeysOnly}
		}

		resp, err := resolverFor(c, g).Resolve(he, hc)
		if err != nil {
			return graphaction.Result{}, err
		}
		return graphaction.Result{HandlerContext: map[string]any{
			"envsResponse": map[string]any{
				"type":       "envsAndOrChangesets",
				"envs":       map[string]any{"keys": resp.EnvKeys, "blobs": resp.EnvBlobs},
				"changesets": map[string]any{"keys": resp.CsKeys, "blobs": resp.CsBlobs},
				"timestamp":  c.Now,
			},
		}}, nil
	},
	Response: func(c *api.Context, g map[string]*db.Object, hc map[string]any, userGraph map[string]map[string]any, graphUpdatedAt, now int64) any {
		return hc["envsResponse"]
	},
}

// handlerScopes mirrors getHandlerEnvsResponse: one scope per env parent plus,
// for apps, one per connected block. The changeset createdAfter lookup keys
// connected blocks by their own id (usually unset) — a TS quirk kept verbatim.
func handlerScopes(g map[string]*db.Object, envParentIds []string, blobType string, createdAfter map[string]int64) []Scope {
	gc := graph.NewCtx(g)
	var scopes []Scope
	for _, id := range envParentIds {
		scopes = append(scopes, Scope{BlobType: blobType, EnvParentId: id, CreatedAfter: createdAfter[id]})
		ep := g[id]
		if ep == nil {
			// ids are validated against the augmented user graph, which carries
			// the synthetic community license; it has no org-graph row
			continue
		}
		if t, _ := ep.Body["type"].(string); t == "app" {
			for _, b := range gc.ConnectedBlocksForApp(id) {
				bid, _ := b.Body["id"].(string)
				scopes = append(scopes, Scope{BlobType: blobType, EnvParentId: bid, CreatedAfter: createdAfter[bid]})
			}
		}
	}
	return scopes
}

// ResolveAll resolves the all-branch envs/changesets for a session-style
// response (LOAD_DEVICE_GRANT, LOAD_INVITE, REDEEM_RECOVERY_KEY).
func ResolveAll(c *api.Context, g map[string]*db.Object, keysOnly bool) (*Response, error) {
	he := &HandlerEnvs{All: true, KeysOnly: keysOnly}
	return resolverFor(c, g).Resolve(he, &HandlerEnvs{All: true, KeysOnly: keysOnly})
}

func resolverFor(c *api.Context, g map[string]*db.Object) *Resolver {
	return &Resolver{
		C:         c,
		G:         g,
		UserGraph: graphaction.ApiUserGraph(c, g),
		OrgID:     c.OrgID(),
		UserID:    c.UserID(),
		DeviceID:  c.Auth.DeviceID(),
	}
}
