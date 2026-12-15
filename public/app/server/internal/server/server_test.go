package server

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/envkey/envkey/public/app/server/internal/api"
)

type okDB struct{}

func (okDB) PingContext(context.Context) error { return nil }
func (okDB) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errors.New("no db in unit tests")
}
func (okDB) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("no db in unit tests")
}

type errDB struct{}

func (errDB) PingContext(context.Context) error { return errors.New("db down") }
func (errDB) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errors.New("db down")
}
func (errDB) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, errors.New("db down")
}

// testHandler wires the surface with no routes, which is what the C0 gate checks.
func testHandler(db DB) http.Handler { return Handler(db, &api.Env{}, nil, "") }

// C0 gate: the static + error-fallback surface must match the TS server's captured
// fixtures (status, content-type presence/value, exact body).
func TestC0Surface(t *testing.T) {
	h := testHandler(okDB{})

	const actionErr = `{"type":"error","error":{"name":"Error","message":"No handler matched the API action type","code":404}}`
	const fetchErr = `{"type":"error","error":{"name":"Not found","message":"Not found","code":404}}`
	notFoundBody := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>Cannot GET /no-such-route</pre>\n</body>\n</html>\n"

	cases := []struct {
		name    string
		method  string
		path    string
		reqBody string
		status  int
		ctype   string // "" = must be absent/empty
		body    string
	}{
		{"health", "GET", "/health", "", 200, "application/json; charset=utf-8", `{"type":"success"}`},
		{"db-health", "GET", "/db-health", "", 200, "application/json; charset=utf-8", `{"type":"success"}`},
		{"root", "GET", "/", "", 200, "", "API OK"},
		{"action-missing-type", "POST", "/action", "{}", 404, "application/json; charset=utf-8", actionErr},
		{"action-invalid", "POST", "/action", `{"type":"bogus"}`, 404, "application/json; charset=utf-8", actionErr},
		{"fetch-get", "GET", "/fetch", "", 404, "application/json; charset=utf-8", fetchErr},
		{"fetch-head", "HEAD", "/fetch", "", 404, "", ""},
		{"route-404", "GET", "/no-such-route", "", 404, "text/html; charset=utf-8", notFoundBody},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body *strings.Reader
			if tc.reqBody != "" {
				body = strings.NewReader(tc.reqBody)
			} else {
				body = strings.NewReader("")
			}
			req := httptest.NewRequest(tc.method, tc.path, body)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.status {
				t.Errorf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.ctype {
				t.Errorf("content-type = %q, want %q", got, tc.ctype)
			}
			if rec.Body.String() != tc.body {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.body)
			}
		})
	}
}

// The unknown-route fallback must also carry Express finalhandler's security headers.
func TestNotFoundSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler(okDB{}).ServeHTTP(rec, httptest.NewRequest("GET", "/nope", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'" {
		t.Errorf("csp = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("nosniff = %q", got)
	}
}

// db-health: 200 success when the DB pings, 500 dbError shape when it fails.
func TestDBHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	testHandler(okDB{}).ServeHTTP(rec, httptest.NewRequest("GET", "/db-health", nil))
	if rec.Code != 200 || rec.Body.String() != `{"type":"success"}` {
		t.Errorf("ok db: %d %q", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	testHandler(errDB{}).ServeHTTP(rec, httptest.NewRequest("GET", "/db-health", nil))
	want := `{"type":"error","error":true,"errorStatus":500,"errorReason":"dbError"}`
	if rec.Code != 500 || rec.Body.String() != want {
		t.Errorf("err db: %d %q, want 500 %q", rec.Code, rec.Body.String(), want)
	}
}

func TestActionMethodAndMalformedBody(t *testing.T) {
	h := testHandler(okDB{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/action", strings.NewReader("{}")))
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /action = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/action", strings.NewReader("{")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("POST /action malformed = %d, want 400", rec.Code)
	}
}

func TestFetchHeadRequiresSignedSourceIP(t *testing.T) {
	h := handleFetch(okDB{}, &api.Env{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/fetch?envkeyIdPart=abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("HEAD without signature = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/fetch?envkeyIdPart=bad-part", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"name":"Not found"`) {
		t.Errorf("route-level 404 = %d %s", rec.Code, rec.Body.String())
	}
}

func TestFetchSignedSourceIPVerification(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	h := handleFetch(okDB{}, &api.Env{FailoverSigningPubkey: pub})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/fetch?envkeyIdPart=abc&signedSourceIp=not-base64!", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid signature = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/fetch?envkeyIdPart=abc&signedSourceIp=not-base64!", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsigned failover config = %d, want 400", rec.Code)
	}

	h = handleFetch(okDB{}, &api.Env{})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/fetch?envkeyIdPart=abc&signedSourceIp=not-base64!", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("missing failover key = %d, want 500", rec.Code)
	}
}

// --ui-dist: the fork's single-host UI mount (a minor breakaway from the TS
// server). The bundle uses relative asset paths, so /ui/ needs no rewriting;
// deep links fall back to index.html (the UI is a single page); only
// index.html is uncached, hashed assets cache long.
func TestUIServing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>ui</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte("js"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Handler(okDB{}, &api.Env{}, nil, dir)
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec
	}

	if rec := get("/ui/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "ui") ||
		rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("GET /ui/ = %d %q cc=%q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if rec := get("/ui/index.js"); rec.Code != 200 || rec.Body.String() != "js" ||
		rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("GET /ui/index.js = %d %q cc=%q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if rec := get("/ui/index.js.map"); rec.Code != 404 || strings.Contains(rec.Body.String(), "ui") {
		t.Fatalf("GET missing map = %d %q, want 404", rec.Code, rec.Body.String())
	}
	if rec := get("/ui/missing.js"); rec.Code != 404 {
		t.Fatalf("GET missing js = %d, want 404", rec.Code)
	}
	if rec := get("/ui/apps/whatever"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "ui") {
		t.Fatalf("SPA fallback = %d %q", rec.Code, rec.Body.String())
	}
	if rec := get("/ui"); rec.Code != 301 {
		t.Fatalf("GET /ui = %d, want 301 to /ui/", rec.Code)
	}
	// Traversal must never leak outside the bundle directory (the mux cleans
	// the path or the fallback serves index.html).
	if rec := get("/ui/../../etc/passwd"); strings.Contains(rec.Body.String(), "root:") {
		t.Fatalf("traversal leaked a passwd body")
	}

	// Disabled by default: no uiDist, no /ui/.
	rec := httptest.NewRecorder()
	Handler(okDB{}, &api.Env{}, nil, "").ServeHTTP(rec, httptest.NewRequest("GET", "/ui/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ui disabled: GET /ui/ = %d, want 404", rec.Code)
	}
}
