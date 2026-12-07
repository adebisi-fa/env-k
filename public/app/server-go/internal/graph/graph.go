// Package graph loads and indexes the org graph. This increment covers the raw
// load (getOrgGraph); the permitted-view computation (getUserGraph /
// getPermittedGraphObjects) arrives with the full app/env permission model.
package graph

import (
	"context"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
)

// GetOrgGraph loads all active graph objects for an org plus the shared billing
// objects, indexed by each object's id — mirrors api/shared/src/graph.getOrgGraph.
// The org objects are queried by pkey=orgId, scope "g|" (every graph object's
// skey starts with "g|"), ordered by orderIndex then createdAt.
func GetOrgGraph(ctx context.Context, tx db.DBTX, orgID string) (map[string]*db.Object, error) {
	billing, err := db.Query(ctx, tx, db.QueryParams{Pkey: []string{"billing"}})
	if err != nil {
		return nil, err
	}
	objs, err := db.Query(ctx, tx, db.QueryParams{
		Pkey:   []string{orgID},
		Scope:  []string{"g|"},
		SortBy: "orderIndex,createdAt",
	})
	if err != nil {
		return nil, err
	}
	g := make(map[string]*db.Object, len(billing)+len(objs))
	for _, list := range [][]db.Object{billing, objs} {
		for i := range list {
			o := &list[i]
			if id, ok := o.Body["id"].(string); ok && id != "" {
				g[id] = o
			}
		}
	}
	return g, nil
}
