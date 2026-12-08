package graphaction_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server-go/internal/api"
	"github.com/envkey/envkey/public/app/server-go/internal/auth"
	"github.com/envkey/envkey/public/app/server-go/internal/db"
	"github.com/envkey/envkey/public/app/server-go/internal/graph"
	"github.com/envkey/envkey/public/app/server-go/internal/graphaction"
	"github.com/envkey/envkey/public/app/server-go/internal/graphkey"
	"github.com/envkey/envkey/public/app/server-go/internal/uid"
)

// TestConcurrentGraphUpdateConflict: two transactions with the same
// graphUpdatedAt; the second blocks on the org row lock, sees the first
// commit, and is rejected with 400 "client graph outdated" before any write.
func TestConcurrentGraphUpdateConflict(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	pool, err := db.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx := context.Background()

	orgID, userID := uid.New(), uid.New()
	const startGraphUpdatedAt = int64(1_700_000_000_000)

	orgKey := graphkey.Org(orgID)
	userKey := graphkey.OrgUser(orgID, userID)
	orgBody := map[string]any{
		"type": "org", "id": orgID, "name": "Lock Test",
		"graphUpdatedAt": startGraphUpdatedAt, "createdAt": startGraphUpdatedAt,
		"updatedAt": startGraphUpdatedAt,
	}
	userBody := map[string]any{
		"type": "orgUser", "id": userID, "orgRoleId": "role",
		"email": "lock@test.dev", "createdAt": startGraphUpdatedAt,
		"updatedAt": startGraphUpdatedAt,
	}

	setup, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertObjects(ctx, setup, []db.Put{
		{Pkey: orgKey.Pkey, Skey: orgKey.Skey, Body: orgBody,
			CreatedAt: startGraphUpdatedAt, UpdatedAt: startGraphUpdatedAt},
		{Pkey: userKey.Pkey, Skey: userKey.Skey, Body: userBody,
			CreatedAt: startGraphUpdatedAt, UpdatedAt: startGraphUpdatedAt},
	}); err != nil {
		setup.Rollback()
		t.Fatal(err)
	}
	if err := setup.Commit(); err != nil {
		t.Fatal(err)
	}
	defer pool.ExecContext(ctx, "DELETE FROM objects WHERE pkey = ?", orgID)

	// tx1 locks the org row, bumps graphUpdatedAt, and holds the lock.
	tx1, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	if _, err := graph.GetLockedOrgGraphUpdatedAt(ctx, tx1, orgID); err != nil {
		t.Fatal(err)
	}
	lockedOrg := orgBody
	lockedOrg["graphUpdatedAt"] = startGraphUpdatedAt + 1
	lockedOrg["updatedAt"] = startGraphUpdatedAt + 1
	if err := insertObjects(ctx, tx1, []db.Put{{
		Pkey: orgKey.Pkey, Skey: orgKey.Skey, Body: lockedOrg,
		CreatedAt: startGraphUpdatedAt, UpdatedAt: startGraphUpdatedAt + 1,
	}}); err != nil {
		t.Fatal(err)
	}

	called := false
	routes := map[string]graphaction.Handler{"NOOP": {
		Update: func(c *api.Context, payload json.RawMessage, g map[string]*db.Object, now int64) (graphaction.Result, error) {
			called = true
			return graphaction.Result{}, nil
		},
	}}
	orgObj := &db.Object{Pkey: orgKey.Pkey, Skey: orgKey.Skey, Body: orgBody}
	userObj := &db.Object{Pkey: userKey.Pkey, Skey: userKey.Skey, Body: userBody}

	type outcome struct {
		err    error
		result any
	}
	done := make(chan outcome, 1)
	go func() {
		tx2, err := pool.BeginTx(ctx, nil)
		if err != nil {
			done <- outcome{err: err}
			return
		}
		defer tx2.Rollback()
		c := &api.Context{Ctx: ctx, Tx: tx2, Now: startGraphUpdatedAt,
			Action: &api.Action{Type: "envkey/api/BULK_GRAPH_ACTION"},
			Auth:   &auth.Context{Org: orgObj, User: userObj}}
		subs := []graphaction.SubAction{{Type: "envkey/api/NOOP"}}
		subs[0].Meta.GraphUpdatedAt = startGraphUpdatedAt
		raw, _ := json.Marshal(subs)
		c.Action.Payload = raw
		res, _, err := graphaction.Bulk(routes)(c)
		done <- outcome{err: err, result: res}
	}()

	select {
	case out := <-done:
		t.Fatalf("second action finished before the lock released: %v", out.err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}

	select {
	case out := <-done:
		var apiErr *api.Error
		if !errors.As(out.err, &apiErr) || apiErr.Status != 400 ||
			apiErr.Message != "client graph outdated" {
			t.Fatalf("want 400 client graph outdated, got %v", out.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second action never unblocked")
	}
	if called {
		t.Fatal("handler ran despite the stale graphUpdatedAt")
	}
}

func insertObjects(ctx context.Context, tx *sql.Tx, puts []db.Put) error {
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: puts}, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	return db.ExecuteTransactionStatements(ctx, tx, stmts)
}
