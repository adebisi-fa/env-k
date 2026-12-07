package db

import (
	"context"
	"os"
	"testing"
)

// Round-trip: write rows through the ported statement compiler, read them back
// through the ported read path, assert they match — all inside a rolled-back
// transaction so nothing persists. Run with DB_INTEGRATION=1 + DATABASE_* env.
func TestWriteRoundTrip(t *testing.T) {
	if os.Getenv("DB_INTEGRATION") == "" {
		t.Skip("set DB_INTEGRATION=1 + DATABASE_* env to run against a live MySQL")
	}
	pool, err := Open()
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

	order := int64(5)
	items := ObjectTransactionItems{
		Puts: []Put{{
			Pkey: "go-rt", Skey: "g|rt|1",
			Body:      map[string]any{"type": "test", "name": "hello"},
			CreatedAt: 1, UpdatedAt: 2, OrderIndex: &order,
		}},
	}
	stmts, err := ObjectTransactionStatements(items, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	o, err := GetDB(ctx, tx, DbKey{Pkey: "go-rt", Skey: "g|rt|1"}, nil, "")
	if err != nil || o == nil {
		t.Fatalf("GetDB after put: %v %v", o, err)
	}
	if o.Body["name"] != "hello" || o.OrderIndex == nil || *o.OrderIndex != 5 {
		t.Errorf("after put: body=%v orderIndex=%v", o.Body, o.OrderIndex)
	}

	// update the body + updatedAt
	upStmts, err := ObjectTransactionStatements(ObjectTransactionItems{
		Updates: []KeyUpdate{{
			Key: DbKey{Pkey: "go-rt", Skey: "g|rt|1"},
			Obj: Put{Body: map[string]any{"type": "test", "name": "changed"}, UpdatedAt: 3},
		}},
	}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := ExecuteTransactionStatements(ctx, tx, upStmts); err != nil {
		t.Fatal(err)
	}
	o, _ = GetDB(ctx, tx, DbKey{Pkey: "go-rt", Skey: "g|rt|1"}, nil, "")
	if o.Body["name"] != "changed" || o.UpdatedAt != 3 {
		t.Errorf("after update: body=%v updatedAt=%d", o.Body, o.UpdatedAt)
	}

	// soft-delete → active read returns nil, deleted read returns the row
	delStmts, err := ObjectTransactionStatements(ObjectTransactionItems{
		SoftDeleteKeys: []DbKey{{Pkey: "go-rt", Skey: "g|rt|1"}},
	}, 9999)
	if err != nil {
		t.Fatal(err)
	}
	if err := ExecuteTransactionStatements(ctx, tx, delStmts); err != nil {
		t.Fatal(err)
	}
	tr := true
	fa := false
	if active, _ := GetDB(ctx, tx, DbKey{Pkey: "go-rt", Skey: "g|rt|1"}, &fa, ""); active != nil {
		t.Errorf("active read after soft-delete should be nil")
	}
	if d, _ := GetDB(ctx, tx, DbKey{Pkey: "go-rt", Skey: "g|rt|1"}, &tr, ""); d == nil || d.DeletedAt == nil || *d.DeletedAt != 9999 {
		t.Errorf("deleted read after soft-delete = %+v", d)
	}
}
