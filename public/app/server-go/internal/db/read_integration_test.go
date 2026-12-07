package db

import (
	"context"
	"os"
	"testing"
)

// Live check against a real MySQL (dev). Insert a known row in a transaction,
// read it back through the ported read path, assert the decode, roll back — so
// nothing is persisted. Run with: DB_INTEGRATION=1 DATABASE_* env set.
func TestReadIntegration(t *testing.T) {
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
	defer tx.Rollback() // nothing is committed

	const pkey, skey = "go-parity-test", "g|test|1"
	body := `{"type":"test","id":"1","name":"hello"}`
	data := `{"data":"cipher","nonce":"n"}`
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO objects (pkey,skey,fullKey,body,data,createdAt,updatedAt,bytes,orderIndex,secondaryIndex)
		 VALUES (?,?,?,?,?,?,?,?,?,?)`,
		pkey, skey, pkey+"|"+skey, body, data, 1000, 2000, len(body), 7, "sec-idx"); err != nil {
		t.Fatal(err)
	}

	t.Run("GetDB", func(t *testing.T) {
		o, err := GetDB(ctx, tx, DbKey{Pkey: pkey, Skey: skey}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if o == nil {
			t.Fatal("GetDB returned nil")
		}
		if o.Body["type"] != "test" || o.Body["name"] != "hello" {
			t.Errorf("body = %v", o.Body)
		}
		if o.CreatedAt != 1000 || o.UpdatedAt != 2000 {
			t.Errorf("timestamps = %d/%d", o.CreatedAt, o.UpdatedAt)
		}
		if o.DeletedAt != nil {
			t.Errorf("deletedAt = %v, want nil (0 = active, TS truthiness)", *o.DeletedAt)
		}
		if o.OrderIndex == nil || *o.OrderIndex != 7 {
			t.Errorf("orderIndex = %v", o.OrderIndex)
		}
		if o.SecondaryIndex == nil || *o.SecondaryIndex != "sec-idx" {
			t.Errorf("secondaryIndex = %v", o.SecondaryIndex)
		}
		if string(o.Data) != data {
			t.Errorf("data = %q, want %q", o.Data, data)
		}
	})

	t.Run("Query by pkey", func(t *testing.T) {
		objs, err := Query(ctx, tx, QueryParams{Pkey: []string{pkey}})
		if err != nil {
			t.Fatal(err)
		}
		if len(objs) != 1 || objs[0].Skey != skey {
			t.Fatalf("query returned %d rows", len(objs))
		}
	})

	t.Run("GetDB missing → nil", func(t *testing.T) {
		o, err := GetDB(ctx, tx, DbKey{Pkey: pkey, Skey: "nope"}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if o != nil {
			t.Errorf("expected nil for missing key, got %+v", o)
		}
	})
}
