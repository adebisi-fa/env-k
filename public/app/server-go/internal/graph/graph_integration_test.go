package graph

import (
	"context"
	"os"
	"testing"

	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
)

func TestGetOrgGraphIntegration(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	pool, err := db.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx := context.Background()
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	const orgID = "go-graph-org"
	puts := []db.Put{
		{Pkey: graphkey.Org(orgID).Pkey, Skey: graphkey.Org(orgID).Skey,
			Body: map[string]any{"id": orgID, "type": "org"}, CreatedAt: 1, UpdatedAt: 1},
		{Pkey: graphkey.OrgUser(orgID, "u1").Pkey, Skey: graphkey.OrgUser(orgID, "u1").Skey,
			Body: map[string]any{"id": "u1", "type": "orgUser"}, CreatedAt: 2, UpdatedAt: 2},
		{Pkey: graphkey.OrgRole(orgID, "r1").Pkey, Skey: graphkey.OrgRole(orgID, "r1").Skey,
			Body: map[string]any{"id": "r1", "type": "orgRole"}, CreatedAt: 3, UpdatedAt: 3},
	}
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: puts}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	g, err := GetOrgGraph(ctx, tx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{orgID, "u1", "r1"} {
		if g[id] == nil {
			t.Errorf("graph missing object id %q (have %d objects)", id, len(g))
		}
	}
	if g["u1"].Body["type"] != "orgUser" {
		t.Errorf("u1 type = %v", g["u1"].Body["type"])
	}
}
