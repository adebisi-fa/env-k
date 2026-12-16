package trust

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/auth"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

func keyPut(key db.DbKey, body map[string]any, now int64) db.Put {
	var secondary *string
	if key.SecondaryIndex != "" {
		s := key.SecondaryIndex
		secondary = &s
	}
	return db.Put{Pkey: key.Pkey, Skey: key.Skey, Body: body, CreatedAt: now, UpdatedAt: now,
		SecondaryIndex: secondary}
}

func TestUpdateTrustedRootIntegration(t *testing.T) {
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
	orgID := "org-" + uid.New()
	userID := "user-" + uid.New()
	deviceID := "dev-" + uid.New()
	cliID := "cli-" + uid.New()
	replID := "repl-" + uid.New()

	deviceKey := graphkey.OrgUserDevice(orgID, userID, deviceID)
	cliKey := graphkey.CliUser(orgID, cliID)
	replKey := graphkey.RootPubkeyReplacement(orgID, replID)
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{
		keyPut(deviceKey, map[string]any{
			"type": "orgUserDevice", "id": deviceID, "userId": userID, "name": "device",
		}, now),
		keyPut(cliKey, map[string]any{"type": "cliUser", "id": cliID, "name": "cli"}, now),
		keyPut(replKey, map[string]any{
			"type": "rootPubkeyReplacement", "id": replID,
			"processedAtById": map[string]any{deviceID: false, cliID: false},
		}, now),
	}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
	device, err := db.GetDB(ctx, tx, deviceKey, nil, "")
	if err != nil || device == nil {
		t.Fatalf("device load: %v", err)
	}
	cliUser, err := db.GetDB(ctx, tx, cliKey, nil, "")
	if err != nil || cliUser == nil {
		t.Fatalf("cli user load: %v", err)
	}
	org := &db.Object{Pkey: orgID, Skey: "g|org", Body: map[string]any{"type": "org", "id": orgID}}

	payload, _ := json.Marshal(map[string]any{
		"replacementIds":    []string{replID},
		"signedTrustedRoot": map[string]any{"data": "new-root"},
	})
	c := &api.Context{Ctx: ctx, Tx: tx, Now: now, Auth: &auth.Context{
		Type: "tokenAuthContext", Org: org, User: &db.Object{Body: map[string]any{"id": userID}},
		OrgUserDevice: device,
	}, Action: &api.Action{Type: "envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY", Payload: payload}}
	resp, items, err := UpdateTrustedRootPubkey(c)
	if err != nil {
		t.Fatalf("device update: %v", err)
	}
	if r := resp.(map[string]any); r["type"] != "success" {
		t.Fatalf("response = %v", resp)
	}
	exec := func(it db.ObjectTransactionItems, at int64) {
		st, err := db.ObjectTransactionStatements(it, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.ExecuteTransactionStatements(ctx, tx, st); err != nil {
			t.Fatal(err)
		}
	}
	exec(items, now)
	updatedDevice, err := db.GetDB(ctx, tx, deviceKey, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(updatedDevice.Body["signedTrustedRoot"].(json.RawMessage)) != `{"data":"new-root"}` ||
		updatedDevice.Body["trustedRootUpdatedAt"] != float64(now) {
		t.Fatalf("device trusted root = %+v", updatedDevice.Body)
	}
	replRow, _ := db.GetDB(ctx, tx, replKey, nil, "")
	if replRow.DeletedAt != nil {
		t.Fatal("replacement deleted before CLI target processed it")
	}

	// CLI user target completes the multi-target replacement.
	c.Now = now + 1
	c.Auth = &auth.Context{
		Type: "cliUserAuthContext", Org: org, User: cliUser,
	}
	resp, items, err = UpdateTrustedRootPubkey(c)
	if err != nil {
		t.Fatalf("cli update: %v", err)
	}
	if r := resp.(map[string]any); r["type"] != "success" {
		t.Fatalf("response = %v", resp)
	}
	exec(items, now+1)
	replRow, _ = db.GetDB(ctx, tx, replKey, nil, "")
	if replRow.DeletedAt == nil || *replRow.DeletedAt != now+1 {
		t.Fatalf("fully processed replacement deletedAt = %v", replRow.DeletedAt)
	}
	updatedCLI, _ := db.GetDB(ctx, tx, cliKey, nil, "")
	if string(updatedCLI.Body["signedTrustedRoot"].(json.RawMessage)) != `{"data":"new-root"}` {
		t.Fatalf("cli trusted root = %+v", updatedCLI.Body)
	}

	// Missing and already-processed replacement errors.
	missingPayload, _ := json.Marshal(map[string]any{
		"replacementIds": []string{"missing-" + uid.New()}, "signedTrustedRoot": map[string]any{"data": "x"}})
	c.Action = &api.Action{Type: "envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY", Payload: missingPayload}
	_, _, err = UpdateTrustedRootPubkey(c)
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 404 || apiErr.Message != "Root pubkey replacement missing" {
		t.Fatalf("missing replacement err = %v", err)
	}
	c.Action = &api.Action{Type: "envkey/api/UPDATE_TRUSTED_ROOT_PUBKEY", Payload: payload}
	_, _, err = UpdateTrustedRootPubkey(c)
	if !errors.As(err, &apiErr) || apiErr.Status != 400 {
		t.Fatalf("already processed err = %v", err)
	}
}
