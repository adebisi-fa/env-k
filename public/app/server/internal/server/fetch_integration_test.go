package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type txOnlyDB struct{ q db.DBTX }

func (txOnlyDB) PingContext(context.Context) error { return nil }
func (txOnlyDB) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errors.New("no background tx")
}
func (d txOnlyDB) QueryContext(ctx context.Context, qs string, args ...any) (*sql.Rows, error) {
	return d.q.QueryContext(ctx, qs, args...)
}

func seedFetchKey(t *testing.T, ctx context.Context, tx *sql.Tx, key db.DbKey, body map[string]any, now int64) {
	t.Helper()
	var secondary *string
	if key.SecondaryIndex != "" {
		s := key.SecondaryIndex
		secondary = &s
	}
	items := db.ObjectTransactionItems{Puts: []db.Put{{
		Pkey: key.Pkey, Skey: key.Skey, Body: body, CreatedAt: now, UpdatedAt: now,
		SecondaryIndex: secondary,
	}}}
	stmts, err := db.ObjectTransactionStatements(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ExecuteTransactionStatements(ctx, tx, stmts); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRouteIntegration(t *testing.T) {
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
	appID := "app-" + uid.New()
	part := "part" + strings.ReplaceAll(uid.New(), "-", "")
	badPart := "bad" + strings.ReplaceAll(uid.New(), "-", "")
	ipPart := "ip" + strings.ReplaceAll(uid.New(), "-", "")
	seedFetchKey(t, ctx, tx, graphkey.GeneratedEnvkey(orgID, appID, part), map[string]any{
		"type": "generatedEnvkey", "id": "ge-" + uid.New(), "envkeyIdPart": part,
		"envkeyIdPartHash": crypto.Sha256(part),
		"pubkey":           json.RawMessage(`{"keys":{"signingKey":"x","encryptionKey":"y"}}`),
		"keyableParentId":  "kp-1",
	}, now)
	seedFetchKey(t, ctx, tx, graphkey.GeneratedEnvkey(orgID, appID, badPart), map[string]any{
		"type": "generatedEnvkey", "id": "ge-bad", "envkeyIdPart": badPart,
		"envkeyIdPartHash": "wrong",
		"pubkey":           json.RawMessage(`{"keys":{"signingKey":"x","encryptionKey":"y"}}`),
	}, now)
	seedFetchKey(t, ctx, tx, graphkey.GeneratedEnvkey(orgID, appID, ipPart), map[string]any{
		"type": "generatedEnvkey", "id": "ge-ip", "envkeyIdPart": ipPart,
		"envkeyIdPartHash": crypto.Sha256(ipPart), "allowedIps": []any{"10.0.0.1"},
		"pubkey": json.RawMessage(`{"keys":{"signingKey":"x","encryptionKey":"y"}}`),
	}, now)

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	ip := "192.0.2.10"
	signed := base64.StdEncoding.EncodeToString(append(ed25519.Sign(priv, []byte(ip)), []byte(ip)...))
	h := handleFetch(txOnlyDB{q: tx}, &api.Env{
		FailoverSigningPubkey: base64.StdEncoding.EncodeToString(pub),
	})
	do := func(method, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	get := do(http.MethodGet, "/fetch?envkeyIdPart="+part)
	if get.Code != 200 || !strings.Contains(get.Body.String(), `"type":"fetchResult"`) {
		t.Fatalf("GET active fetch = %d %s", get.Code, get.Body.String())
	}
	if rec := do(http.MethodGet, "/fetch?envkeyIdPart=bad-id"); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"name":"Not found"`) {
		t.Fatalf("GET malformed id = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/fetch"); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"name":"Not found"`) {
		t.Fatalf("GET missing id = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/fetch?envkeyIdPart="+badPart); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"message":"not found"`) {
		t.Fatalf("GET hash mismatch = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/fetch?envkeyIdPart="+ipPart); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"message":"not found"`) {
		t.Fatalf("GET IP denial = %d %s", rec.Code, rec.Body.String())
	}
	allowedSigned := base64.StdEncoding.EncodeToString(append(ed25519.Sign(priv, []byte("10.0.0.1")), []byte("10.0.0.1")...))
	if rec := do(http.MethodGet, "/fetch?envkeyIdPart="+ipPart+"&signedSourceIp="+url.QueryEscape(allowedSigned)); rec.Code != 200 {
		t.Fatalf("GET allowed signed IP = %d %s", rec.Code, rec.Body.String())
	}
	headURL := "/fetch?envkeyIdPart=" + part + "&signedSourceIp=" + url.QueryEscape(signed)
	if rec := do(http.MethodHead, headURL); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Fatalf("HEAD active fetch = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodHead, "/fetch?envkeyIdPart=bad-id&signedSourceIp="+url.QueryEscape(signed)); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Fatalf("HEAD malformed id = %d %q", rec.Code, rec.Body.String())
	}
}
