package emailverify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

func TestActiveEmailVerification(t *testing.T) {
	const token = "email-token"
	valid := &db.Object{Body: map[string]any{"token": token}}
	if !activeEmailVerification(valid, token) {
		t.Fatal("active verification rejected")
	}
	if activeEmailVerification(nil, token) {
		t.Fatal("nil verification accepted")
	}
	deletedAt := int64(1)
	deleted := &db.Object{DeletedAt: &deletedAt, Body: map[string]any{"token": token}}
	if activeEmailVerification(deleted, token) {
		t.Fatal("deleted verification accepted")
	}
	if activeEmailVerification(&db.Object{Body: map[string]any{"token": "other"}}, token) {
		t.Fatal("mismatched body token accepted")
	}
	if activeEmailVerification(valid, "wrong") {
		t.Fatal("wrong token accepted")
	}
}

func TestCheckIntegration(t *testing.T) {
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

	now := time.Now().UnixMilli()
	email := "go-check-" + uid.New() + "@example.com"
	const token = "go-check-token"
	ev := db.Put{Pkey: Pkey(email), Skey: token, CreatedAt: now, UpdatedAt: now,
		Body: map[string]any{"type": "emailVerification", "token": token, "email": email,
			"authType": "sign_up", "expiresAt": now + 60_000}}
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{ev}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	check := func(email, token string) (any, db.ObjectTransactionItems, error) {
		raw, _ := json.Marshal(map[string]any{"email": email, "token": token})
		return Check(&api.Context{Ctx: ctx, Tx: tx, Now: now, Env: &api.Env{},
			Action: &api.Action{Type: "envkey/api/CHECK_EMAIL_TOKEN_VALID", Payload: raw}})
	}
	resp, items, err := check(email, token)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if body := resp.(map[string]any); body["type"] != "success" {
		t.Fatalf("response = %v", body)
	}
	if len(items.Puts) != 0 || len(items.Updates) != 0 || len(items.SoftDeleteKeys) != 0 || len(items.HardDeleteKeys) != 0 {
		t.Fatalf("Check mutated transaction items: %+v", items)
	}
	_, _, err = check(email, "wrong-token")
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 401 || apiErr.Message != "email token invalid" {
		t.Fatalf("wrong token err = %v, want 401 email token invalid", err)
	}
}
