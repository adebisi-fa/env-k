package fetch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/envkey/envkey/public/app/server/internal/api"
	"github.com/envkey/envkey/public/app/server/internal/crypto"
	"github.com/envkey/envkey/public/app/server/internal/db"
	"github.com/envkey/envkey/public/app/server/internal/graphkey"
	"github.com/envkey/envkey/public/app/server/internal/uid"
)

func fetchKeyPut(key db.DbKey, body map[string]any, now int64) db.Put {
	var secondary *string
	if key.SecondaryIndex != "" {
		s := key.SecondaryIndex
		secondary = &s
	}
	return db.Put{Pkey: key.Pkey, Skey: key.Skey, Body: body, CreatedAt: now, UpdatedAt: now,
		SecondaryIndex: secondary}
}

func TestFetchAndTrustedRootUpdateIntegration(t *testing.T) {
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

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	orgID := "org-" + uid.New()
	appID := "app-" + uid.New()
	geID := "ge-" + uid.New()
	part := "part" + strings.ReplaceAll(uid.New(), "-", "")
	replID := "repl-" + uid.New()
	pubkeyRaw, _ := json.Marshal(map[string]any{"keys": map[string]any{
		"signingKey":    base64.StdEncoding.EncodeToString(pub),
		"encryptionKey": base64.StdEncoding.EncodeToString(pub),
	}})
	geKey := graphkey.GeneratedEnvkey(orgID, appID, part)
	replKey := graphkey.RootPubkeyReplacement(orgID, replID)
	badPart := "bad" + strings.ReplaceAll(uid.New(), "-", "")
	badKey := graphkey.GeneratedEnvkey(orgID, appID, badPart)
	ipPart := "ip" + strings.ReplaceAll(uid.New(), "-", "")
	ipKey := graphkey.GeneratedEnvkey(orgID, appID, ipPart)
	stmts, err := db.ObjectTransactionStatements(db.ObjectTransactionItems{Puts: []db.Put{
		fetchKeyPut(geKey, map[string]any{
			"type": "generatedEnvkey", "id": geID, "envkeyIdPart": part,
			"envkeyIdPartHash": crypto.Sha256(part), "pubkey": json.RawMessage(pubkeyRaw),
			"encryptedPrivkey":  json.RawMessage(`{"data":"ep"}`),
			"signedTrustedRoot": json.RawMessage(`{"data":"old-root"}`),
			"keyableParentId":   "kp-1", "keyableParentType": "server", "appId": appID,
		}, now),
		fetchKeyPut(replKey, map[string]any{
			"type": "rootPubkeyReplacement", "id": replID,
			"processedAtById": map[string]any{geID: false},
		}, now),
		fetchKeyPut(badKey, map[string]any{
			"type": "generatedEnvkey", "id": "ge-bad", "envkeyIdPart": badPart,
			"envkeyIdPartHash": "wrong", "pubkey": json.RawMessage(pubkeyRaw),
		}, now),
		fetchKeyPut(ipKey, map[string]any{
			"type": "generatedEnvkey", "id": "ge-ip", "envkeyIdPart": ipPart,
			"envkeyIdPartHash": crypto.Sha256(ipPart), "pubkey": json.RawMessage(pubkeyRaw),
			"allowedIps": []any{"10.0.0.1"},
		}, now),
	}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}

	// Shared fetch load: active, malformed/missing, hash mismatch, IP denial.
	res, err := Load(ctx, tx, part, "1.2.3.4")
	if err != nil {
		t.Fatalf("Load active: %v", err)
	}
	if res.Response["type"] != "fetchResult" || res.Response["orgId"] != orgID {
		t.Fatalf("fetch response = %+v", res.Response)
	}
	if _, err := Load(ctx, tx, "bad-part", "1.2.3.4"); !isFetchNotFound(err) {
		t.Fatalf("malformed id err = %v", err)
	}
	if _, err := Load(ctx, tx, "", "1.2.3.4"); !isFetchNotFound(err) {
		t.Fatalf("missing id err = %v", err)
	}
	if _, err := Load(ctx, tx, badPart, "1.2.3.4"); !isFetchNotFound(err) {
		t.Fatalf("hash mismatch err = %v", err)
	}
	if _, err := Load(ctx, tx, ipPart, "1.2.3.4"); !isFetchNotFound(err) {
		t.Fatalf("ip denial err = %v", err)
	}
	if _, err := Load(ctx, tx, ipPart, "10.0.0.1"); err != nil {
		t.Fatalf("allowed ip rejected: %v", err)
	}

	// Direct POST /action FETCH_ENVKEY dispatch.
	payload, _ := json.Marshal(map[string]any{"envkeyIdPart": part})
	c := &api.Context{Ctx: ctx, Tx: tx, Now: now, RequestIP: "1.2.3.4",
		Action: &api.Action{Type: "envkey/api/FETCH_ENVKEY", Payload: payload}}
	directResp, _, err := FetchEnvkey(c)
	if err != nil {
		t.Fatalf("direct FETCH_ENVKEY: %v", err)
	}
	if r := directResp.(map[string]any); r["type"] != "fetchResult" || r["orgId"] != orgID {
		t.Fatalf("direct fetch response = %+v", directResp)
	}

	// Direct trusted-root update via generated-envkey signature.
	signedRoot := json.RawMessage(`{"data":"new-root"}`)
	signedData, _ := json.Marshal([]any{part, orgID, []string{replID}, signedRoot})
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signedData))
	updatePayload, _ := json.Marshal(map[string]any{
		"envkeyIdPart": part, "orgId": orgID, "replacementIds": []string{replID},
		"signedTrustedRoot": signedRoot, "signature": signature,
	})
	c.Action = &api.Action{Type: "envkey/api/ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY", Payload: updatePayload}
	resp, items, err := UpdateTrustedRootPubkey(c)
	if err != nil {
		t.Fatalf("fetch trusted root update: %v", err)
	}
	if r := resp.(map[string]any); r["type"] != "success" {
		t.Fatalf("update response = %+v", resp)
	}
	stmts, err = db.ObjectTransactionStatements(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
	updated, _ := db.GetDBBySecondaryIndex(ctx, tx, part, nil, "")
	if string(updated.Body["signedTrustedRoot"].(json.RawMessage)) != `{"data":"new-root"}` {
		t.Fatalf("updated trusted root = %+v", updated.Body)
	}
	replRow, _ := db.GetDB(ctx, tx, replKey, nil, "")
	if replRow.DeletedAt == nil || *replRow.DeletedAt != now {
		t.Fatalf("replacement deletedAt = %v", replRow.DeletedAt)
	}

	// Invalid signature and missing generated envkey.
	badSigPayload, _ := json.Marshal(map[string]any{
		"envkeyIdPart": part, "orgId": orgID, "replacementIds": []string{replID},
		"signedTrustedRoot": signedRoot, "signature": "bad",
	})
	c.Action = &api.Action{Type: "envkey/api/ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY", Payload: badSigPayload}
	_, _, err = UpdateTrustedRootPubkey(c)
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 401 || apiErr.Message != "invalid signature" {
		t.Fatalf("bad signature err = %v", err)
	}
	missingPayload, _ := json.Marshal(map[string]any{
		"envkeyIdPart": "missing-" + uid.New(), "orgId": orgID,
		"replacementIds": []string{replID}, "signedTrustedRoot": signedRoot, "signature": signature,
	})
	c.Action = &api.Action{Type: "envkey/api/ENVKEY_FETCH_UPDATE_TRUSTED_ROOT_PUBKEY", Payload: missingPayload}
	_, _, err = UpdateTrustedRootPubkey(c)
	if !errors.As(err, &apiErr) || apiErr.Status != 404 || apiErr.Message != "not found" {
		t.Fatalf("missing envkey err = %v", err)
	}
}

func isFetchNotFound(err error) bool {
	var apiErr *api.Error
	return errors.As(err, &apiErr) && apiErr.Status == 404 && apiErr.Message == "not found"
}
